package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/github"
	"jove.run/jove/internal/store"
)

// publishTries is how many times jove tries to open a pull request before
// giving up, when GitHub's failures look temporary.
const publishTries = 4

// errNotInstalled means the GitHub App was uninstalled from the account the
// repository lives in.
var errNotInstalled = errors.New("the GitHub App isn't installed for this repository")

// repoAccess mints the token a runner clones with: read-only, for one
// repository. It's never cached; the cache holds full installation tokens,
// which runners must never see.
func (s *Server) repoAccess(ctx context.Context, repo store.ProjectRepo) (*api.RepoAccess, error) {
	if repo.InstallationID == 0 {
		return nil, errNotInstalled
	}
	app := s.githubApp()
	if app == nil {
		return nil, errors.New("GitHub isn't connected")
	}
	jwt, err := github.AppJWT(*app, time.Now())
	if err != nil {
		return nil, err
	}
	tok, err := s.gh.ScopedToken(ctx, jwt, repo.InstallationID, github.TokenScope{
		RepositoryIDs: []int64{repo.ID},
		Permissions:   map[string]string{"contents": "read"},
	})
	if err != nil {
		return nil, err
	}
	var rp github.Repo
	for _, r := range tok.Repositories {
		if r.ID == repo.ID {
			rp = r
		}
	}
	if rp.DefaultBranch == "" {
		// GitHub lists the repositories a scoped token reaches; ask directly
		// if this one wasn't there.
		if rp, err = s.gh.GetRepo(ctx, tok.Token, repo.FullName); err != nil {
			return nil, err
		}
	}
	full := rp.FullName // the current name, if it was renamed
	if full == "" {
		full = repo.FullName
	}
	return &api.RepoAccess{
		FullName: full, CloneURL: "https://github.com/" + full + ".git", DefaultBranch: rp.DefaultBranch,
		Token: tok.Token, ExpiresAt: tok.ExpiresAt,
	}, nil
}

// claimFailed undoes a claim jove couldn't give the runner repository access
// for. If GitHub says the access is gone, retrying won't help until someone
// fixes it, and the task would sit at the head of the queue starving the
// runner's other projects; so the task fails, saying what to fix, and
// claimFailed reports true. Otherwise the task goes back to the queue as if
// it had never been claimed: no attempt, no expiry.
func (s *Server) claimFailed(runner store.Runner, claim store.Claim, err error) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	repo := claim.Repo.FullName
	if msg := lostAccess(repo, err); msg != "" {
		s.log.Warn("failing a task: jove can't reach its repository", "task", claim.Task.Ref(), "repo", repo, "err", err)
		if err := s.store.FailClaim(ctx, claim.AttemptID, msg); err != nil {
			s.log.Error("failing a task jove can't start", "task", claim.Task.Ref(), "err", err)
		}
		return true
	}
	s.log.Error("couldn't get a repository token for a runner; the task goes back to the queue",
		"task", claim.Task.Ref(), "repo", repo, "runner", runner.Ref, "err", err)
	if err := s.store.ReturnClaim(ctx, claim.AttemptID); err != nil {
		s.log.Error("returning a claim", "task", claim.Task.Ref(), "err", err)
	}
	s.hub.notify()
	return false
}

// lostAccess explains a failure to reach a repository that won't fix
// itself, or returns "" for one that might (GitHub having a bad moment).
func lostAccess(repo string, err error) string {
	if errors.Is(err, errNotInstalled) {
		return fmt.Sprintf("jove's GitHub app is no longer installed where %s lives. Connect GitHub again in the group's settings, then retry the task.", repo)
	}
	var ge *github.Error
	if !errors.As(err, &ge) {
		return ""
	}
	switch {
	case ge.Status == http.StatusNotFound, ge.Status == http.StatusUnprocessableEntity,
		ge.Status == http.StatusForbidden && !rateLimited(ge):
		return fmt.Sprintf("jove can't reach %s on GitHub any more (GitHub said: %s). Give the jove GitHub app access to the repository, or connect another one in the project's settings, then retry the task.", repo, ge.Explain())
	}
	return ""
}

func rateLimited(e *github.Error) bool {
	return e.Status == http.StatusTooManyRequests ||
		e.Status == http.StatusForbidden && strings.Contains(strings.ToLower(e.Message), "rate limit")
}

// wakePublisher tells the publisher there may be a pull request to open.
func (s *Server) wakePublisher() {
	select {
	case s.publishWake <- struct{}{}:
	default: // it's already due to look
	}
}

// publishLoop opens the pull requests completed attempts are waiting on, one
// at a time: any left over from before a restart first, then each time a
// completion wakes it. A slow timer catches anything a failed database call
// left behind.
func (s *Server) publishLoop(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		ids, err := s.store.OpeningPRs(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.Error("listing pull requests to open", "err", err)
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				return
			}
			s.publish(ctx, id)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.publishWake:
		case <-tick.C:
		}
	}
}

// publish opens one attempt's pull request, trying again while GitHub's
// failures look temporary, and records how it went. If the server is
// stopping, it leaves the pull request waiting for the next start.
func (s *Server) publish(ctx context.Context, attemptID int64) {
	p, err := s.store.Publication(ctx, attemptID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
			s.log.Error("loading a pull request to open", "attempt", attemptID, "err", err)
		}
		return
	}
	ref := fmt.Sprintf("%s/%s#%d", p.Owner, p.Project, p.Task)
	if !p.Current {
		if err := s.store.PRFailed(ctx, attemptID, "the task was canceled before jove opened its pull request"); err != nil {
			s.log.Error("recording a pull request jove won't open", "task", ref, "err", err)
		}
		return
	}
	for try := 1; ; try++ {
		pr, branch, err := s.openPR(ctx, p)
		if err == nil {
			if err := s.store.PROpened(ctx, attemptID, pr.Number, pr.HTMLURL, branch); err != nil {
				s.log.Error("recording an opened pull request", "task", ref, "url", pr.HTMLURL, "err", err)
				return
			}
			s.log.Info("opened a pull request", "task", ref, "url", pr.HTMLURL)
			return
		}
		if ctx.Err() != nil {
			return
		}
		if github.HasStatus(err, http.StatusUnauthorized) {
			s.forgetInstallationToken(p.InstallationID)
		}
		msg, temporary := explainPublish(p, err)
		if temporary && try < publishTries {
			wait := s.publishBackoff << (try - 1)
			s.log.Warn("opening a pull request failed; trying again", "task", ref, "in", wait, "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			continue
		}
		s.log.Error("giving up on a pull request", "task", ref, "repo", p.Repo, "err", err)
		if err := s.store.PRFailed(ctx, attemptID, msg); err != nil {
			s.log.Error("recording a failed pull request", "task", ref, "err", err)
		}
		return
	}
}

// Steps in opening a pull request, as the task's people would put them.
const (
	stepToken  = "give jove access to the repository"
	stepRepo   = "look up the repository"
	stepBase   = "find the commit the runner started from"
	stepBlob   = "store the changed files"
	stepTree   = "build the commit's files"
	stepCommit = "make the commit"
	stepBranch = "create the branch"
	stepPull   = "open the pull request"
)

// publishError is a failed step in opening a pull request.
type publishError struct {
	step string
	err  error
}

func (e *publishError) Error() string { return e.step + ": " + e.err.Error() }
func (e *publishError) Unwrap() error { return e.err }

// openPR turns an attempt's changes into a commit on a new branch and opens
// a pull request from it, with the installation's full token (which never
// leaves the server). It can be run again after a failure or a crash:
// blobs, trees and commits are just objects, and a branch or pull request a
// previous run left behind is picked up rather than duplicated.
func (s *Server) openPR(ctx context.Context, p store.Publication) (github.PullRequest, string, error) {
	var none github.PullRequest
	fail := func(step string, err error) (github.PullRequest, string, error) {
		return none, "", &publishError{step, err}
	}
	if p.InstallationID == 0 {
		return fail(stepToken, errNotInstalled)
	}
	token, err := s.installationToken(ctx, p.InstallationID)
	if err != nil {
		return fail(stepToken, err)
	}
	repo, err := s.gh.GetRepo(ctx, token, p.Repo)
	if err != nil {
		return fail(stepRepo, err)
	}
	full := repo.FullName
	base, err := s.gh.GetCommit(ctx, token, full, p.BaseSHA)
	if err != nil {
		return fail(stepBase, err)
	}
	entries := make([]github.TreeEntry, 0, len(p.Files))
	for _, f := range p.Files {
		e := github.TreeEntry{Path: f.Path, Mode: f.Mode, Type: "blob"}
		if f.Deleted {
			// A null SHA deletes the path; GitHub still wants a mode and type.
			e.Mode = "100644"
		} else {
			sha, err := s.gh.CreateBlob(ctx, token, full, f.Content)
			if err != nil {
				return fail(stepBlob, err)
			}
			e.SHA = &sha
		}
		entries = append(entries, e)
	}
	tree, err := s.gh.CreateTree(ctx, token, full, base.Tree.SHA, entries)
	if err != nil {
		return fail(stepTree, err)
	}
	commit, err := s.gh.CreateCommit(ctx, token, full, s.commitMessage(p), tree, []string{p.BaseSHA})
	if err != nil {
		return fail(stepCommit, err)
	}
	branch := branchName(p)
	if err := s.pushBranch(ctx, token, full, branch, commit, tree); err != nil {
		return fail(stepBranch, err)
	}
	// GitHub merges against the default branch as it is now, so it doesn't
	// matter if it has moved on since the runner cloned it.
	pr, err := s.gh.CreatePull(ctx, token, full, github.NewPullRequest{
		Title: p.Title, Head: branch, Base: repo.DefaultBranch, Body: s.prBody(p),
	})
	if github.HasStatus(err, http.StatusUnprocessableEntity) {
		// Perhaps a previous run opened it and crashed before recording it.
		if open, ferr := s.gh.OpenPull(ctx, token, full, branch); ferr == nil && open != nil {
			return *open, branch, nil
		}
	}
	if err != nil {
		return fail(stepPull, err)
	}
	return pr, branch, nil
}

// pushBranch points a new branch at commit. If the branch exists, a run that
// crashed partway left it: it's kept if it already holds the same files, and
// moved to the new commit otherwise.
func (s *Server) pushBranch(ctx context.Context, token, repo, branch, commit, tree string) error {
	err := s.gh.CreateBranch(ctx, token, repo, branch, commit)
	if err == nil || !github.HasStatus(err, http.StatusUnprocessableEntity, http.StatusConflict) {
		return err
	}
	existing, gerr := s.gh.GetBranch(ctx, token, repo, branch)
	if gerr != nil {
		return err
	}
	if c, cerr := s.gh.GetCommit(ctx, token, repo, existing); cerr == nil && c.Tree.SHA == tree {
		return nil
	}
	return s.gh.MoveBranch(ctx, token, repo, branch, commit)
}

// branchName is jove/<project>-<task number>, with -<attempt> added after
// the first attempt so a retry never collides with an earlier pull request.
func branchName(p store.Publication) string {
	project := p.Project
	for strings.Contains(project, "..") { // allowed in project names, not in git refs
		project = strings.ReplaceAll(project, "..", ".")
	}
	name := fmt.Sprintf("jove/%s-%d", project, p.Task)
	if p.Attempt > 1 {
		name += fmt.Sprintf("-%d", p.Attempt)
	}
	return name
}

func (s *Server) taskURL(p store.Publication) string {
	return fmt.Sprintf("%s/%s/%s?task=%d", s.cfg.PublicURL, p.Owner, p.Project, p.Task)
}

// commitMessage is the task's title, the agent's summary, and a link back to
// the task.
func (s *Server) commitMessage(p store.Publication) string {
	var b strings.Builder
	b.WriteString(p.Title + "\n\n")
	if p.Summary != "" {
		b.WriteString(p.Summary + "\n\n")
	}
	b.WriteString("Task: " + s.taskURL(p) + "\n")
	return b.String()
}

// prBody is the agent's summary, who did the work, and a link back to the
// task.
func (s *Server) prBody(p store.Publication) string {
	summary := p.Summary
	if summary == "" {
		summary = "_The agent didn't write a summary._"
	}
	return fmt.Sprintf("%s\n\n---\n\nDone by %s's runner `%s` with %s, attempt %d, for [%s/%s#%d](%s) on jove.\nMerging this pull request marks the task done.\n",
		summary, p.RunnerOwner, p.RunnerName, p.Agent, p.Attempt, p.Owner, p.Project, p.Task, s.taskURL(p))
}

// explainPublish says, for the task's people, why opening a pull request
// failed, and whether trying again soon might help.
func explainPublish(p store.Publication, err error) (msg string, temporary bool) {
	step := stepPull
	var pe *publishError
	if errors.As(err, &pe) {
		step = pe.step
	}
	if errors.Is(err, errNotInstalled) {
		return lostAccess(p.Repo, err), false
	}
	var ge *github.Error
	if !errors.As(err, &ge) {
		return "jove couldn't reach GitHub to open the pull request. Retry the task to try again.", true
	}
	switch {
	case ge.Status >= 500 || ge.Status == http.StatusUnauthorized || rateLimited(ge):
		return fmt.Sprintf("GitHub kept failing (%d %s) when jove tried to %s. Retry the task to try again.", ge.Status, ge.Explain(), step), true
	case step == stepBase && (ge.Status == http.StatusNotFound || ge.Status == http.StatusUnprocessableEntity):
		return fmt.Sprintf("%s no longer has the commit the runner started from (%.7s); it may have been force-pushed away. Retry the task to start again from the default branch.", p.Repo, p.BaseSHA), false
	case ge.Status == http.StatusNotFound && (step == stepToken || step == stepRepo):
		return fmt.Sprintf("jove lost access to %s on GitHub. Give the jove GitHub app access to the repository, then retry the task.", p.Repo), false
	case ge.Status == http.StatusForbidden || ge.Status == http.StatusNotFound:
		return fmt.Sprintf("GitHub didn't let jove %s in %s (%s). Check that the jove GitHub app can reach the repository and has its contents and pull request permissions, then retry the task.", step, p.Repo, ge.Explain()), false
	}
	return fmt.Sprintf("GitHub wouldn't let jove %s in %s: %s", step, p.Repo, ge.Explain()), false
}
