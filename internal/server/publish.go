package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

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
		if rp, err = s.findRepo(ctx, tok.Token, repo.ID, repo.FullName); err != nil {
			return nil, err
		}
	}
	full := rp.FullName // the current name, if it was renamed
	if full == "" {
		full = repo.FullName
	}
	return &api.RepoAccess{
		FullName: full, CloneURL: strings.TrimSuffix(s.gh.WebBase, "/") + "/" + full + ".git", DefaultBranch: rp.DefaultBranch,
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
		ge.Status == http.StatusForbidden && !ge.RateLimited:
		return fmt.Sprintf("jove can't reach %s on GitHub any more (GitHub said: %s). Give the jove GitHub app access to the repository, or connect another one in the project's settings, then retry the task.", repo, ge.Explain())
	}
	return ""
}

// The publisher waits out GitHub's rate limits rather than failing: as long
// as GitHub asks, up to maxRateLimitWait at a time, and up to
// rateLimitPatience in all for one pull request. Secondary limits usually
// ask for a minute or so. Other pull requests wait their turn meanwhile, so
// the patience has an end; past it, the pull request fails, saying to retry
// later.
const (
	maxRateLimitWait  = 10 * time.Minute
	rateLimitPatience = 30 * time.Minute
)

// patiently lets the GitHub calls under ctx wait out rate limits, saying so
// in the log.
func (s *Server) patiently(ctx context.Context, what string) context.Context {
	return github.WaitOutRateLimits(ctx, github.RateLimitWaits{
		Max: maxRateLimitWait, Total: rateLimitPatience,
		OnWait: func(wait time.Duration, err *github.Error) {
			s.log.Warn("GitHub is rate limiting jove; waiting before "+what, "wait", wait, "err", err)
		},
	})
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
		// Close superseded pull requests first, so the old one is gone by
		// the time a task's next attempt opens its own.
		superseded, err := s.store.SupersededPRs(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.Error("listing superseded pull requests", "err", err)
		}
		for _, pr := range superseded {
			if ctx.Err() != nil {
				return
			}
			s.closeSuperseded(ctx, pr)
		}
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

// withRetries runs fn, trying again with backoff while GitHub's failures
// look temporary, up to publishTries times in all. It returns fn's last
// error; if the server is stopping, it returns early with whatever fn said.
func (s *Server) withRetries(ctx context.Context, installationID int64, what string, fn func() error) error {
	for try := 1; ; try++ {
		err := fn()
		if err == nil || ctx.Err() != nil {
			return err
		}
		if github.HasStatus(err, http.StatusUnauthorized) {
			s.forgetInstallationToken(installationID)
		}
		if !temporary(err) || try == publishTries {
			return err
		}
		wait := s.publishBackoff << (try - 1)
		s.log.Warn(what+" failed; trying again", "in", wait, "err", err)
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
	}
}

// temporary reports whether a GitHub failure might go away on its own: no
// answer at all, GitHub's own errors, or a token it stopped accepting (a
// fresh one is minted next time). A rate limit isn't: the call already
// waited as long as jove will (see patiently), and asking again sooner than
// GitHub said only makes it worse.
func temporary(err error) bool {
	if errors.As(err, new(*workflowError)) {
		return false
	}
	var ge *github.Error
	if !errors.As(err, &ge) {
		return true
	}
	return ge.Status >= 500 || ge.Status == http.StatusUnauthorized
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
		reason := "the task went back to the queue before jove opened this pull request; its next attempt opens a new one"
		if p.TaskStatus == api.StatusCanceled {
			reason = "the task was canceled before jove opened its pull request"
		}
		if err := s.store.PRFailed(ctx, attemptID, reason); err != nil {
			s.log.Error("recording a pull request jove won't open", "task", ref, "err", err)
		}
		return
	}
	var pr github.PullRequest
	var branch string
	what := "opening a pull request for " + ref
	ctx = s.patiently(ctx, what)
	err = s.withRetries(ctx, p.InstallationID, what, func() (err error) {
		pr, branch, err = s.openPR(ctx, p)
		return err
	})
	switch {
	case err == nil:
		superseded, err := s.store.PROpened(ctx, attemptID, pr.Number, pr.HTMLURL, branch)
		if err != nil {
			s.log.Error("recording an opened pull request", "task", ref, "url", pr.HTMLURL, "err", err)
			return
		}
		s.log.Info("opened a pull request", "task", ref, "url", pr.HTMLURL)
		if superseded {
			s.wakePublisher() // the task moved on meanwhile; close it again
		}
	case ctx.Err() != nil:
		// Stopping: the next start picks it up.
	default:
		msg := explainPublish(p, err)
		s.log.Error("giving up on a pull request", "task", ref, "repo", p.Repo, "err", err)
		if err := s.store.PRFailed(ctx, attemptID, msg); err != nil {
			s.log.Error("recording a failed pull request", "task", ref, "err", err)
		}
	}
}

// closeSuperseded closes a pull request left behind when someone requested
// changes on its task: the task's next attempt opens a new one. If GitHub
// won't let jove close it, jove says so in the log and stops trying; the
// task has already moved on.
func (s *Server) closeSuperseded(ctx context.Context, pr store.SupersededPR) {
	done := func() {
		if err := s.store.SupersededPRClosed(ctx, pr.ID); err != nil {
			s.log.Error("recording a closed superseded pull request", "task", pr.Task, "err", err)
		}
	}
	if pr.Number == 0 {
		// It was still opening; publish won't open it now, or PROpened queues
		// it again with its number.
		done()
		return
	}
	loc, ok, err := s.store.PRRepo(ctx, pr.TaskID, pr.Number)
	switch {
	case err != nil:
		s.log.Error("finding a superseded pull request's repository", "task", pr.Task, "err", err)
		return
	case !ok || loc.InstallationID == 0:
		s.log.Warn("can't close a superseded pull request: jove no longer has its repository", "task", pr.Task, "url", pr.URL)
		done()
		return
	}
	installationID, repoID := loc.InstallationID, loc.RepoID
	ctx = s.patiently(ctx, "closing "+pr.URL)
	err = s.withRetries(ctx, installationID, "closing "+pr.URL, func() error {
		token, err := s.installationToken(ctx, installationID)
		if err != nil {
			return err
		}
		if repoID == 0 {
			rp, err := s.findRepo(ctx, token, 0, loc.Repo)
			if err != nil {
				return err
			}
			repoID = rp.ID
		}
		err = s.gh.ClosePull(ctx, token, repoID, pr.Number)
		if github.HasStatus(err, http.StatusUnprocessableEntity) {
			return errMerged // GitHub won't close a merged pull request
		}
		return err
	})
	switch {
	case ctx.Err() != nil:
		return
	case errors.Is(err, errMerged):
		done()
		return
	case err != nil:
		s.log.Error("couldn't close a superseded pull request; leaving it open", "task", pr.Task, "url", pr.URL, "err", err)
		done()
		return
	}
	// Say why on the pull request before the task shows it closed, so anyone
	// following the link finds the reason. A failed comment doesn't stop it.
	token, err := s.installationToken(ctx, installationID)
	if err == nil {
		err = s.gh.Comment(ctx, token, repoID, pr.Number, fmt.Sprintf(
			"Changes were requested on [%s](%s), so jove closed this pull request. The task's next attempt will open a new one.",
			pr.Task, s.taskLink(pr.Task)))
	}
	if err != nil {
		s.log.Warn("commenting on a superseded pull request", "url", pr.URL, "err", err)
	}
	if err := s.store.PRSuperseded(ctx, pr.TaskID, pr.Number); err != nil {
		s.log.Error("recording a superseded pull request", "task", pr.Task, "err", err)
		return
	}
	done()
	s.log.Info("closed a superseded pull request", "task", pr.Task, "url", pr.URL)
}

// errMerged means a pull request was merged before jove could close it.
var errMerged = errors.New("the pull request is already merged")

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
	stepCheck  = "check what the change touches"
)

// workflowDir is where GitHub Actions workflows live.
const workflowDir = ".github/workflows"

// workflowPaths lists the files under workflowDir a change touches.
func workflowPaths(files []store.PublishFile) []string {
	var paths []string
	for _, f := range files {
		if f.Path == workflowDir || strings.HasPrefix(f.Path, workflowDir+"/") {
			paths = append(paths, f.Path)
		}
	}
	return paths
}

// workflowError means a change touches GitHub Actions workflows, which the
// jove app can't change: GitHub wants the Workflows permission for that.
type workflowError struct {
	paths []string
	err   error // GitHub's refusal, if jove got as far as asking
}

func (e *workflowError) Error() string {
	msg := "the jove app can't change GitHub Actions workflows: " + strings.Join(e.paths, ", ")
	if e.err != nil {
		msg += " (" + e.err.Error() + ")"
	}
	return msg
}

func (e *workflowError) Unwrap() error { return e.err }

// refusedWorkflow reports whether GitHub refused a write for touching a
// workflow without the Workflows permission. GitHub doesn't document the
// answer for its API; a git push gets "refusing to allow a GitHub App to
// create or update workflow ... without `workflows` permission". So this
// takes any refusal that mentions workflows.
func refusedWorkflow(err error) bool {
	var ge *github.Error
	if !errors.As(err, &ge) || ge.RateLimited ||
		!github.HasStatus(err, http.StatusForbidden, http.StatusNotFound, http.StatusUnprocessableEntity) {
		return false
	}
	return strings.Contains(strings.ToLower(ge.Message+" "+strings.Join(ge.Details, " ")), "workflow")
}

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
	workflows := workflowPaths(p.Files)
	fail := func(step string, err error) (github.PullRequest, string, error) {
		var pe *publishError
		if errors.As(err, &pe) {
			step, err = pe.step, pe.err
		}
		if len(workflows) > 0 && refusedWorkflow(err) {
			err = &workflowError{paths: workflows, err: err}
		}
		if errors.As(err, new(*workflowError)) {
			// If the owner grants the permission, the next try should see
			// it, not a cached token from before.
			s.forgetInstallationToken(p.InstallationID)
		}
		return none, "", &publishError{step, err}
	}
	if p.InstallationID == 0 {
		return fail(stepToken, errNotInstalled)
	}
	access, err := s.installationAccess(ctx, p.InstallationID)
	if err != nil {
		return fail(stepToken, err)
	}
	token := access.token
	// GitHub refuses changes to workflows from an app without the Workflows
	// permission, which jove's doesn't ask for. The token lists what the
	// installation granted, so jove can say so before writing anything; if
	// GitHub didn't list it, fail catches the refusal instead.
	if len(workflows) > 0 && access.perms != nil && access.perms["workflows"] != "write" {
		return fail(stepCheck, &workflowError{paths: workflows})
	}
	// Everything from here on goes by the repository's id, so a rename since
	// the runner claimed the task doesn't matter.
	repo, err := s.findRepo(ctx, token, p.RepoID, p.Repo)
	if err != nil {
		return fail(stepRepo, err)
	}
	id := repo.ID
	base, err := s.gh.GetCommit(ctx, token, id, p.BaseSHA)
	if err != nil {
		return fail(stepBase, err)
	}
	tree, err := s.buildTree(ctx, token, id, base.Tree.SHA, p.Files)
	if err != nil {
		return fail(stepTree, err) // or the step buildTree says
	}
	commit, err := s.gh.CreateCommit(ctx, token, id, s.commitMessage(p), tree, []string{p.BaseSHA})
	if err != nil {
		return fail(stepCommit, err)
	}
	branch := branchName(p)
	if err := s.pushBranch(ctx, token, id, branch, commit, tree); err != nil {
		return fail(stepBranch, err)
	}
	// GitHub merges against the default branch as it is now, so it doesn't
	// matter if it has moved on since the runner cloned it.
	pr, err := s.gh.CreatePull(ctx, token, id, github.NewPullRequest{
		Title: p.Title, Head: branch, Base: repo.DefaultBranch, Body: s.prBody(p),
	})
	if github.HasStatus(err, http.StatusUnprocessableEntity) {
		// Perhaps a previous run opened it and crashed before recording it.
		owner, _, _ := strings.Cut(repo.FullName, "/") // its owner now
		if open, ferr := s.gh.OpenPull(ctx, token, id, owner, branch); ferr == nil && open != nil {
			return *open, branch, nil
		}
	}
	if err != nil {
		return fail(stepPull, err)
	}
	return pr, branch, nil
}

// inlineBudget is how much of a change goes inline, as content in the
// create-tree request, rather than through a create-blob request per file:
// files of at most file bytes, at most tree bytes of them in one request.
type inlineBudget struct{ file, tree int }

// defaultInline is the inline budget.
//
// GitHub counts every blob, tree and commit it creates against a secondary
// rate limit of about 80 content-creating requests a minute (and 500 an
// hour), so a blob per file stalls any change of a few hundred files. A tree
// request can instead carry the files themselves, and GitHub stores their
// blobs. Only text can go that way, since content is a JSON string: valid
// UTF-8 without NUL bytes (git's own test for binary). Everything else still
// takes a blob request.
//
// The file limit, 512 KiB, keeps big text files (lockfiles, generated code,
// data) to a blob request of their own. A change is at most
// api.MaxChangesBytes, so there can be at most 40 of them, and an ordinary
// change of source files fits in one tree request.
//
// The tree limit, 4 MiB, caps the content one tree request carries (counted
// before JSON escaping, which adds little to source code). GitHub doesn't
// document a body limit for the endpoint, but it gives up on any request it
// takes more than 10 seconds to process; a few MiB keeps each one quick. A
// bigger change takes a chain of tree requests, each building on the last:
// at most 6 for the largest change jove takes.
var defaultInline = inlineBudget{file: 512 << 10, tree: 4 << 20}

// buildTree makes the commit's tree: base with files applied. Text goes
// inline, within s.inline; other files are stored as blobs first.
// Errors say which step failed, as a *publishError.
func (s *Server) buildTree(ctx context.Context, token string, repoID int64, base string, files []store.PublishFile) (string, error) {
	entries := make([]github.TreeEntry, 0, len(files))
	// Deletions go first, so a path that turns from a file into a directory
	// (or back) is cleared before it's written.
	for _, f := range files {
		if f.Deleted {
			// GitHub wants a mode even for a deletion.
			entries = append(entries, github.TreeEntry{Path: f.Path, Mode: "100644"})
		}
	}
	for _, f := range files {
		if f.Deleted {
			continue
		}
		e := github.TreeEntry{Path: f.Path, Mode: f.Mode}
		if s.inline.fits(f.Content) {
			text := string(f.Content)
			e.Content = &text
		} else {
			sha, err := s.gh.CreateBlob(ctx, token, repoID, f.Content)
			if err != nil {
				return "", &publishError{stepBlob, err}
			}
			e.SHA = sha
		}
		entries = append(entries, e)
	}
	tree := base
	for len(entries) > 0 {
		n, size := 0, 0
		for ; n < len(entries); n++ {
			if c := entries[n].Content; c != nil {
				if size+len(*c) > s.inline.tree && n > 0 {
					break
				}
				size += len(*c)
			}
		}
		var err error
		if tree, err = s.gh.CreateTree(ctx, token, repoID, tree, entries[:n]); err != nil {
			return "", &publishError{stepTree, err}
		}
		entries = entries[n:]
	}
	return tree, nil
}

// fits reports whether a file can go inline in a create-tree request.
func (b inlineBudget) fits(content []byte) bool {
	return len(content) <= b.file && utf8.Valid(content) && bytes.IndexByte(content, 0) < 0
}

// findRepo looks a repository up by GitHub's id for it, which survives
// renames and transfers; by name only if jove has no id for it.
func (s *Server) findRepo(ctx context.Context, token string, id int64, fullName string) (github.Repo, error) {
	if id == 0 {
		return s.gh.GetRepo(ctx, token, fullName)
	}
	return s.gh.GetRepoByID(ctx, token, id)
}

// pushBranch points a new branch at commit. If the branch exists, a run that
// crashed partway left it: it's kept if it already holds the same files, and
// moved to the new commit otherwise.
func (s *Server) pushBranch(ctx context.Context, token string, repoID int64, branch, commit, tree string) error {
	err := s.gh.CreateBranch(ctx, token, repoID, branch, commit)
	if err == nil || !github.HasStatus(err, http.StatusUnprocessableEntity, http.StatusConflict) {
		return err
	}
	existing, gerr := s.gh.GetBranch(ctx, token, repoID, branch)
	if gerr != nil {
		return err
	}
	if c, cerr := s.gh.GetCommit(ctx, token, repoID, existing); cerr == nil && c.Tree.SHA == tree {
		return nil
	}
	return s.gh.MoveBranch(ctx, token, repoID, branch, commit)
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

// taskLink is taskURL for a task ref, owner/name#number.
func (s *Server) taskLink(ref string) string {
	project, number, _ := strings.Cut(ref, "#")
	return s.cfg.PublicURL + "/" + project + "?task=" + number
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

// pathList names paths for people: up to three, then how many more.
func pathList(paths []string) string {
	switch n := len(paths); {
	case n == 1:
		return paths[0]
	case n <= 3:
		return strings.Join(paths[:n-1], ", ") + " and " + paths[n-1]
	default:
		return strings.Join(paths[:3], ", ") + fmt.Sprintf(" and %d more", n-3)
	}
}

// explainPublish says, for the task's people, why jove gave up opening a
// pull request.
func explainPublish(p store.Publication, err error) string {
	step := stepPull
	var pe *publishError
	if errors.As(err, &pe) {
		step = pe.step
	}
	if errors.Is(err, errNotInstalled) {
		return lostAccess(p.Repo, err)
	}
	var we *workflowError
	if errors.As(err, &we) {
		change := "the change to " + pathList(we.paths) + " needs"
		if len(we.paths) > 1 {
			change = "the changes to " + pathList(we.paths) + " need"
		}
		return fmt.Sprintf("The jove app can't change GitHub Actions workflows, so jove didn't open this pull request: %s to be made by a person. "+
			"Or the owner of the jove GitHub app can grant it the Workflows permission (the owner of %s then approves it); then retry the task.", change, p.Repo)
	}
	var ge *github.Error
	switch {
	case !errors.As(err, &ge):
		return "jove couldn't reach GitHub to open the pull request. Retry the task to try again."
	case ge.RateLimited:
		return fmt.Sprintf("GitHub kept rate limiting jove (%s) when it tried to %s, for longer than jove waits for one pull request. Retry the task in a while.", ge.Explain(), step)
	case temporary(err):
		return fmt.Sprintf("GitHub kept failing (%d %s) when jove tried to %s. Retry the task to try again.", ge.Status, ge.Explain(), step)
	case step == stepBase && (ge.Status == http.StatusNotFound || ge.Status == http.StatusUnprocessableEntity):
		return fmt.Sprintf("%s no longer has the commit the runner started from (%.7s); it may have been force-pushed away. Retry the task to start again from the default branch.", p.Repo, p.BaseSHA)
	case ge.Status == http.StatusNotFound && (step == stepToken || step == stepRepo):
		return fmt.Sprintf("jove lost access to %s on GitHub. Give the jove GitHub app access to the repository, then retry the task.", p.Repo)
	case ge.Status == http.StatusForbidden || ge.Status == http.StatusNotFound:
		return fmt.Sprintf("GitHub didn't let jove %s in %s (%s). Check that the jove GitHub app can reach the repository and has its contents and pull request permissions, then retry the task.", step, p.Repo, ge.Explain())
	}
	return fmt.Sprintf("GitHub wouldn't let jove %s in %s: %s", step, p.Repo, ge.Explain())
}
