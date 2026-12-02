package store

import (
	"context"
	"database/sql"
	"errors"

	"jove.run/jove/internal/api"
)

// Publication is what jove needs to open the pull request for an attempt's
// changes.
type Publication struct {
	AttemptID      int64
	Attempt        int    // the attempt's number; 1 for the first try
	Owner, Project string // the jove project
	Task           int64  // the task's number
	Title, Summary string
	RunnerOwner    string // the member whose runner did the work
	RunnerName     string
	Agent          string
	Repo           string // owner/name on GitHub, as it was when the runner claimed the task
	RepoID         int64  // GitHub's id for the repository, which survives renames
	InstallationID int64  // 0 if the GitHub App has been uninstalled since
	BaseSHA        string
	Files          []PublishFile
	// Current is false once the task has moved on since the attempt finished
	// (it was canceled, or sent back with changes requested), so there's no
	// point opening the PR. TaskStatus says where it went.
	Current    bool
	TaskStatus string
}

// prSuperseded is what a pull request says once jove has closed it because
// someone requested changes.
const prSuperseded = "jove closed it: changes were requested, and the task's next attempt opens a new pull request"

// PublishFile is one file to commit; Deleted files have no mode or content.
type PublishFile struct {
	Path    string
	Mode    string // 100644, 100755, or 120000 for a symbolic link
	Content []byte // a symbolic link's is its target
	Deleted bool
}

// OpeningPRs lists the attempts whose pull requests jove still has to open,
// oldest first.
func (s *Store) OpeningPRs(ctx context.Context) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM task_attempts WHERE pr_state = 'opening' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Publication loads an attempt whose pull request jove still has to open,
// files included. It reports ErrNotFound if the attempt isn't waiting for
// one.
func (s *Store) Publication(ctx context.Context, attemptID int64) (Publication, error) {
	p := Publication{AttemptID: attemptID}
	err := s.db.QueryRowContext(ctx, `
		SELECT a.number, po.handle, pr.name, t.number, t.title, a.summary, ru.handle, r.name, r.agent,
		       a.github_repo, COALESCE(a.github_repo_id, 0), COALESCE(a.github_installation_id, 0), a.base_sha,
		       t.status = 'review' AND a.id = `+latestSuccess("t.id")+`, t.status
		FROM task_attempts a
		JOIN tasks t ON t.id = a.task_id
		JOIN projects pr ON pr.id = t.project_id
		JOIN owners po ON po.id = pr.owner_id
		JOIN runners r ON r.id = a.runner_id
		JOIN owners ru ON ru.id = r.user_id
		WHERE a.id = ? AND a.pr_state = 'opening'`, attemptID).Scan(
		&p.Attempt, &p.Owner, &p.Project, &p.Task, &p.Title, &p.Summary, &p.RunnerOwner, &p.RunnerName, &p.Agent,
		&p.Repo, &p.RepoID, &p.InstallationID, &p.BaseSHA, &p.Current, &p.TaskStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return Publication{}, errorf(ErrNotFound, "attempt %d has no pull request waiting to be opened", attemptID)
	}
	if err != nil {
		return Publication{}, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT path, mode, content, deleted FROM attempt_files WHERE attempt_id = ? ORDER BY path`, attemptID)
	if err != nil {
		return Publication{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var f PublishFile
		if err := rows.Scan(&f.Path, &f.Mode, &f.Content, &f.Deleted); err != nil {
			return Publication{}, err
		}
		p.Files = append(p.Files, f)
	}
	return p, rows.Err()
}

// PROpened records the pull request jove opened for an attempt, and lets go
// of the attempt's files. If the task moved on while jove was opening it
// (someone requested changes, or canceled it), the pull request is queued
// to be closed again, like any superseded one, and PROpened reports true.
func (s *Store) PROpened(ctx context.Context, attemptID int64, number int, url, branch string) (superseded bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
			UPDATE task_attempts SET pr_state = 'open', pr_number = ?, pr_url = ?, pr_branch = ?, pr_error = ''
			WHERE id = ? AND pr_state = 'opening'`, number, url, branch, attemptID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM attempt_files WHERE attempt_id = ?`, attemptID); err != nil {
			return err
		}
		a, err := attemptRefs(ctx, tx, attemptID)
		if err != nil {
			return err
		}
		if err := s.event(ctx, tx, 0, "task.pr_opened", eventRefs{project: a.projectID, task: a.taskID}); err != nil {
			return err
		}
		var current bool
		if err := tx.QueryRowContext(ctx,
			`SELECT status = 'review' AND `+latestSuccess("tasks.id")+` = ? FROM tasks WHERE id = ?`,
			attemptID, a.taskID).Scan(&current); err != nil || current {
			return err
		}
		superseded = true
		_, err = tx.ExecContext(ctx,
			`INSERT INTO superseded_prs (task_id, number, url, branch, created_at) VALUES (?, ?, ?, ?, ?)`,
			a.taskID, number, url, branch, s.now().UnixMilli())
		return err
	})
	return superseded, err
}

// PRLocation is where a task's pull request lives on GitHub.
type PRLocation struct {
	Repo           string // owner/name, as it was when the runner claimed the task
	RepoID         int64  // GitHub's id for the repository, which survives renames
	InstallationID int64  // 0 if the GitHub App has been uninstalled since
}

// PRRepo finds where a task's pull request lives: the repository, and the
// GitHub App installation, of the attempt that opened it. ok is false if no
// attempt of the task opened a pull request with that number.
func (s *Store) PRRepo(ctx context.Context, taskID int64, number int) (loc PRLocation, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `
		SELECT github_repo, COALESCE(github_repo_id, 0), COALESCE(github_installation_id, 0) FROM task_attempts
		WHERE task_id = ? AND pr_number = ? ORDER BY id DESC LIMIT 1`, taskID, number).Scan(&loc.Repo, &loc.RepoID, &loc.InstallationID)
	if errors.Is(err, sql.ErrNoRows) {
		return PRLocation{}, false, nil
	}
	return loc, err == nil, err
}

// PRSuperseded records that jove closed a task's pull request on GitHub
// because someone requested changes. The task itself is already back in the
// queue; its next attempt opens a new pull request.
func (s *Store) PRSuperseded(ctx context.Context, taskID int64, number int) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE task_attempts SET pr_state = 'closed', pr_error = ?
		WHERE task_id = ? AND pr_number = ? AND pr_state IN ('opening', 'open')`, prSuperseded, taskID, number)
	return err
}

// PRFailed records that jove gave up opening an attempt's pull request, and
// why, in words the task's people can act on. The task fails too, if it was
// waiting on that pull request, so it can be retried.
func (s *Store) PRFailed(ctx context.Context, attemptID int64, reason string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`UPDATE task_attempts SET pr_state = 'failed', pr_error = ? WHERE id = ? AND pr_state = 'opening'`,
			clip(reason, maxResultLen), attemptID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM attempt_files WHERE attempt_id = ?`, attemptID); err != nil {
			return err
		}
		a, err := attemptRefs(ctx, tx, attemptID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks SET status = 'failed', updated_at = ? WHERE id = ? AND status = 'review' AND `+latestSuccess("tasks.id")+` = ?`,
			s.now().UnixMilli(), a.taskID, attemptID); err != nil {
			return err
		}
		return s.event(ctx, tx, 0, "task.pr_failed", eventRefs{project: a.projectID, task: a.taskID})
	})
}

// PRChange is something that happened to a pull request on GitHub.
type PRChange struct {
	RepoID int64 // GitHub's repository id
	Number int
	State  string // api.PRMerged, api.PRClosed (without merging) or api.PROpen (reopened)
	// SenderGitHubID is the GitHub user who did it; it's recorded as the
	// event's actor if they use jove.
	SenderGitHubID int64
}

// ApplyPRChange updates the attempt whose pull request changed, and its task
// if that's the pull request the task is waiting on: merged means done;
// closed without merging means failed, so it can be retried; reopened means
// back to review. A superseded pull request (someone requested changes, so
// the task is back in the queue with feedback) never moves its task. It
// reports false for pull requests jove didn't open. Repeated deliveries of
// the same change do nothing.
func (s *Store) ApplyPRChange(ctx context.Context, c PRChange) (bool, error) {
	var kind, prError string
	switch c.State {
	case api.PRMerged:
		kind = "task.pr_merged"
	case api.PRClosed:
		kind, prError = "task.pr_closed", "the pull request was closed without merging"
	case api.PROpen:
		kind = "task.pr_reopened"
	default:
		return false, errorf(ErrInvalid, "unknown pull request state %q", c.State)
	}
	found := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var a attemptRow
		var prState, status string
		var current, superseded bool
		err := tx.QueryRowContext(ctx, `
			SELECT a.id, a.task_id, t.project_id, a.pr_state, t.status, a.id = `+latestSuccess("a.task_id")+`,
			       EXISTS (SELECT 1 FROM superseded_prs x WHERE x.task_id = a.task_id AND x.number = a.pr_number)
			FROM task_attempts a JOIN tasks t ON t.id = a.task_id
			WHERE a.github_repo_id = ? AND a.pr_number = ?
			ORDER BY a.id DESC LIMIT 1`, c.RepoID, c.Number).Scan(&a.id, &a.taskID, &a.projectID, &prState, &status, &current, &superseded)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		if prState == c.State {
			return nil
		}
		if superseded && c.State == api.PRClosed {
			prError = prSuperseded
		}
		newStatus := ""
		switch {
		case !current, superseded:
		case c.State == api.PRMerged && (status == api.StatusReview || status == api.StatusFailed):
			newStatus = api.StatusDone
		case c.State == api.PRClosed && status == api.StatusReview:
			newStatus = api.StatusFailed
		case c.State == api.PROpen && status == api.StatusFailed && prState == api.PRClosed:
			newStatus = api.StatusReview
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE task_attempts SET pr_state = ?, pr_error = ? WHERE id = ?`, c.State, prError, a.id); err != nil {
			return err
		}
		if newStatus != "" {
			if _, err := tx.ExecContext(ctx,
				`UPDATE tasks SET status = ?, updated_at = ? WHERE id = ?`, newStatus, s.now().UnixMilli(), a.taskID); err != nil {
				return err
			}
		}
		var actor int64
		if c.SenderGitHubID != 0 {
			err := tx.QueryRowContext(ctx, `SELECT owner_id FROM users WHERE github_id = ?`, c.SenderGitHubID).Scan(&actor)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		return s.event(ctx, tx, actor, kind, eventRefs{project: a.projectID, task: a.taskID})
	})
	return found, err
}

// WatchedPR is a pull request jove opened whose state on GitHub can still
// move a task.
type WatchedPR struct {
	Repo           string // owner/name, for logs
	RepoID         int64
	Number         int
	InstallationID int64
	State          string // what jove last saw: api.PROpen or api.PRClosed
}

// WatchedPRs lists the pull requests to ask GitHub about: every open one,
// and the closed one of a failed task's latest attempt, since reopening it
// sends the task back to review. Pull requests closed because someone
// requested changes, and ones whose installation is gone or suspended,
// aren't watched.
func (s *Store) WatchedPRs(ctx context.Context) ([]WatchedPR, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.github_repo, a.github_repo_id, a.pr_number, a.github_installation_id, a.pr_state
		FROM task_attempts a
		JOIN tasks t ON t.id = a.task_id
		JOIN github_installations i ON i.id = a.github_installation_id AND i.suspended = 0
		WHERE a.pr_number IS NOT NULL AND a.github_repo_id IS NOT NULL AND (
			a.pr_state = 'open'
			OR (a.pr_state = 'closed' AND t.status = 'failed' AND a.id = `+latestSuccess("a.task_id")+`
				AND NOT EXISTS (SELECT 1 FROM superseded_prs x WHERE x.task_id = a.task_id AND x.number = a.pr_number))
		)
		ORDER BY a.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WatchedPR
	for rows.Next() {
		var w WatchedPR
		if err := rows.Scan(&w.Repo, &w.RepoID, &w.Number, &w.InstallationID, &w.State); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// attemptRefs finds the task and project an attempt belongs to.
func attemptRefs(ctx context.Context, q querier, attemptID int64) (attemptRow, error) {
	a := attemptRow{id: attemptID}
	err := q.QueryRowContext(ctx, `
		SELECT a.task_id, t.project_id FROM task_attempts a JOIN tasks t ON t.id = a.task_id
		WHERE a.id = ?`, attemptID).Scan(&a.taskID, &a.projectID)
	return a, err
}
