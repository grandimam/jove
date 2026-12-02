package server

import (
	"context"
	"net/http"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/github"
	"jove.run/jove/internal/store"
)

// prLoop follows the pull requests jove opened, asking GitHub about each one
// that can still move its task: at start, then every Config.PRPoll. jove
// runs on localhost, where GitHub can't deliver webhooks, so it asks.
func (s *Server) prLoop(ctx context.Context) {
	tick := time.NewTicker(s.cfg.PRPoll)
	defer tick.Stop()
	for {
		s.pollPRs(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// pollPRs checks every watched pull request once. Merged moves its task to
// done, closed without merging to failed, and reopened back to review; the
// store ignores a state it has already recorded.
func (s *Server) pollPRs(ctx context.Context) {
	if s.githubApp() == nil {
		return
	}
	prs, err := s.store.WatchedPRs(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("listing pull requests to follow", "err", err)
		}
		return
	}
	for _, w := range prs {
		if ctx.Err() != nil {
			return
		}
		s.pollPR(ctx, w)
	}
}

func (s *Server) pollPR(ctx context.Context, w store.WatchedPR) {
	token, err := s.installationToken(ctx, w.InstallationID)
	if err != nil {
		s.log.Debug("no token to check a pull request", "repo", w.Repo, "number", w.Number, "err", err)
		return
	}
	pr, err := s.gh.GetPull(ctx, token, w.RepoID, w.Number)
	switch {
	case err == nil:
	case github.HasStatus(err, http.StatusUnauthorized):
		s.forgetInstallationToken(w.InstallationID)
		return
	case github.HasStatus(err, http.StatusForbidden, http.StatusNotFound):
		// The App lost access to the repository, or it's gone. A runner
		// claiming the task's next attempt says so; nothing to do here.
		s.log.Debug("can't see a pull request", "repo", w.Repo, "number", w.Number, "err", err)
		return
	default:
		if ctx.Err() == nil {
			s.log.Warn("checking a pull request", "repo", w.Repo, "number", w.Number, "err", err)
		}
		return
	}
	change := store.PRChange{RepoID: w.RepoID, Number: w.Number}
	switch {
	case pr.Merged:
		change.State = api.PRMerged
		if pr.MergedBy != nil {
			change.SenderGitHubID = pr.MergedBy.ID
		}
	case pr.State == "closed":
		change.State = api.PRClosed
	default:
		change.State = api.PROpen
	}
	if change.State == w.State {
		return
	}
	ours, err := s.store.ApplyPRChange(ctx, change)
	switch {
	case err != nil:
		if ctx.Err() == nil {
			s.log.Error("recording a pull request's state", "repo", w.Repo, "number", w.Number, "err", err)
		}
	case ours:
		s.log.Info("pull request "+change.State, "repo", w.Repo, "number", w.Number)
	}
}
