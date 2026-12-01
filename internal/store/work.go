package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"jove.run/jove/internal/api"
)

const maxResultLen = 4000

// Claim is a task handed to a runner.
type Claim struct {
	api.Claim
	// Repo is the project's repository, if it has one. The attempt records
	// it, and the server turns it into the read-only access in
	// Claim.Claim.Repo. InstallationID is 0 if the GitHub App was uninstalled
	// from its account. Never sent to the runner.
	Repo *ProjectRepo `json:"-"`
}

// ClaimTask hands the runner the next queued task it may run, or reports
// false if there is none. pickTask (scheduling.go) decides which task:
// priority, turns between requesters, and the runner's tags and caps.
//
// The membership check is repeated there, not just at registration, so a
// runner stops getting a group's tasks as soon as its owner leaves the group.
func (s *Store) ClaimTask(ctx context.Context, r Runner, lease time.Duration) (Claim, bool, error) {
	var claim Claim
	var taskID int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var projectID int64
		// SCHEDULING: the choice of task lives in pickTask (scheduling.go).
		// It returns sql.ErrNoRows when nothing fits or the runner is capped.
		var err error
		taskID, projectID, err = pickTask(ctx, tx, r, s.now())
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}

		now := s.now()
		expires := now.Add(lease)
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) + 1 FROM task_attempts WHERE task_id = ?`, taskID).Scan(&claim.Attempt); err != nil {
			return err
		}
		if claim.Feedback, err = claimFeedback(ctx, tx, taskID, claim.Attempt); err != nil {
			return err
		}
		if claim.Public, err = projectIsPublic(ctx, tx, projectID); err != nil {
			return err
		}
		// The attempt records the project's repository as it is now, and hands
		// it back, so the runner's access and the pull request match.
		var repoID sql.NullInt64
		var repoName string
		var installationID int64
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO task_attempts (task_id, number, runner_id, started_at, lease_expires_at, github_repo_id, github_repo, github_installation_id)
			SELECT ?, ?, ?, ?, ?, p.github_repo_id, p.github_repo, p.github_installation_id FROM projects p WHERE p.id = ?
			RETURNING id, github_repo_id, github_repo, COALESCE(github_installation_id, 0)`,
			taskID, claim.Attempt, r.ID, now.UnixMilli(), expires.UnixMilli(), projectID).
			Scan(&claim.AttemptID, &repoID, &repoName, &installationID); err != nil {
			return err
		}
		if repoID.Valid {
			claim.Repo = &ProjectRepo{ID: repoID.Int64, FullName: repoName, InstallationID: installationID}
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks SET status = 'running', current_attempt_id = ?, updated_at = ? WHERE id = ?`,
			claim.AttemptID, now.UnixMilli(), taskID); err != nil {
			return err
		}
		claim.LeaseExpiresAt = msTime(expires.UnixMilli())
		claim.LeaseMS = lease.Milliseconds()
		claim.HeartbeatEveryMS = (lease / 3).Milliseconds()
		return s.event(ctx, tx, r.UserID, "task.claimed", eventRefs{project: projectID, task: taskID, runner: r.ID})
	})
	if err != nil || taskID == 0 {
		return Claim{}, false, err
	}
	claim.Task, err = s.taskByID(ctx, taskID)
	return claim, err == nil, err
}

// ReturnClaim puts a task the server has just claimed back in the queue, as
// if it had never been claimed, when jove couldn't give the runner what it
// needs to start (read access to the repository). The runner never heard of
// the attempt, so it counts neither as an attempt nor as an expiry. It does
// nothing if the attempt has already ended.
func (s *Store) ReturnClaim(ctx context.Context, attemptID int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var taskID, runnerID int64
		err := tx.QueryRowContext(ctx,
			`SELECT task_id, runner_id FROM task_attempts WHERE id = ? AND outcome = 'running'`, attemptID).Scan(&taskID, &runnerID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks SET status = 'queued', current_attempt_id = NULL, updated_at = ? WHERE id = ? AND current_attempt_id = ?`,
			s.now().UnixMilli(), taskID, attemptID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM events WHERE id = (
				SELECT MAX(id) FROM events WHERE task_id = ? AND runner_id = ? AND kind = 'task.claimed')`,
			taskID, runnerID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM task_attempts WHERE id = ?`, attemptID)
		return err
	})
}

// FailClaim fails a task the server has just claimed but can't start,
// because jove has lost access to the project's repository. reason says
// what to fix; a person can retry the task once it's fixed. It does nothing
// if the attempt has already ended.
func (s *Store) FailClaim(ctx context.Context, attemptID int64, reason string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		a := attemptRow{id: attemptID}
		err := tx.QueryRowContext(ctx, `
			SELECT a.task_id, t.project_id FROM task_attempts a JOIN tasks t ON t.id = a.task_id
			WHERE a.id = ? AND a.outcome = 'running'`, attemptID).Scan(&a.taskID, &a.projectID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.endAttempt(ctx, tx, a, api.OutcomeFailed, api.StatusFailed, attemptResult{err: clip(reason, maxResultLen)}); err != nil {
			return err
		}
		return s.event(ctx, tx, 0, "task.failed", eventRefs{project: a.projectID, task: a.taskID})
	})
}

// Heartbeat extends the lease on an attempt the runner still holds.
func (s *Store) Heartbeat(ctx context.Context, r Runner, attemptID int64, lease time.Duration) (api.Lease, error) {
	var l api.Lease
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := liveAttempt(ctx, tx, r, attemptID); err != nil {
			return err
		}
		expires := s.now().Add(lease)
		l.ExpiresAt = msTime(expires.UnixMilli())
		_, err := tx.ExecContext(ctx, `UPDATE task_attempts SET lease_expires_at = ? WHERE id = ?`, expires.UnixMilli(), attemptID)
		return err
	})
	return l, err
}

// CompleteAttempt records success. With changes the task goes to review:
// jove keeps the diff for review and, if any files changed, opens a pull
// request with them (its state starts as opening; see Publication). With a
// pull request URL the task goes to review as is. With neither, it's done.
func (s *Store) CompleteAttempt(ctx context.Context, r Runner, attemptID int64, req api.CompleteRequest) (api.Task, error) {
	summary := clip(strings.TrimSpace(req.Summary), maxResultLen)
	prURL := strings.TrimSpace(req.PRURL)
	if prURL != "" && !strings.HasPrefix(prURL, "https://") && !strings.HasPrefix(prURL, "http://") {
		return api.Task{}, errorf(ErrInvalid, "pr_url %q should be an http(s) URL", prURL)
	}
	if req.Changes == nil {
		status := api.StatusDone
		if prURL != "" {
			status = api.StatusReview
		}
		return s.finish(ctx, r, attemptID, api.OutcomeSucceeded, status, attemptResult{summary: summary, prURL: prURL}, "task.completed")
	}
	if prURL != "" {
		return api.Task{}, errorf(ErrInvalid, "send changes or pr_url, not both: jove opens the pull request from the changes")
	}
	ch, err := validateChanges(req.Changes)
	if err != nil {
		return api.Task{}, err
	}
	var taskID int64
	err = s.tx(ctx, func(tx *sql.Tx) error {
		a, err := liveAttempt(ctx, tx, r, attemptID)
		if err != nil {
			return err
		}
		if !a.hasRepo {
			return errorf(ErrInvalid, "this task's project has no GitHub repository, so jove has nowhere to open a pull request; complete the task without changes")
		}
		taskID = a.taskID
		if err := s.endAttempt(ctx, tx, a, api.OutcomeSucceeded, api.StatusReview, attemptResult{summary: summary}); err != nil {
			return err
		}
		prState := ""
		if len(ch.files) > 0 {
			prState = api.PROpening
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE task_attempts SET base_sha = ?, diff = ?, diff_truncated = ?, pr_state = ? WHERE id = ?`,
			ch.baseSHA, ch.diff, ch.diffTruncated, prState, a.id); err != nil {
			return err
		}
		insert, err := tx.PrepareContext(ctx,
			`INSERT INTO attempt_files (attempt_id, path, mode, content, deleted) VALUES (?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer insert.Close()
		for _, f := range ch.files {
			if _, err := insert.ExecContext(ctx, a.id, f.path, f.mode, f.content, f.deleted); err != nil {
				return err
			}
		}
		return s.event(ctx, tx, r.UserID, "task.completed", eventRefs{project: a.projectID, task: a.taskID, runner: r.ID})
	})
	if err != nil {
		return api.Task{}, err
	}
	return s.taskByID(ctx, taskID)
}

// FailAttempt records that the agent couldn't do the task. The task fails
// rather than going to another runner: a task that one agent failed will
// often fail again, and people's quota is theirs to spend. A person can
// retry it.
func (s *Store) FailAttempt(ctx context.Context, r Runner, attemptID int64, req api.FailRequest) (api.Task, error) {
	msg := clip(strings.TrimSpace(req.Error), maxResultLen)
	if msg == "" {
		msg = "no reason given"
	}
	return s.finish(ctx, r, attemptID, api.OutcomeFailed, api.StatusFailed, attemptResult{err: msg}, "task.failed")
}

// ReleaseAttempt hands a task back to the queue, for example when the runner
// is shutting down. It doesn't count against the task.
func (s *Store) ReleaseAttempt(ctx context.Context, r Runner, attemptID int64, req api.ReleaseRequest) (api.Task, error) {
	reason := clip(strings.TrimSpace(req.Reason), maxResultLen)
	return s.finish(ctx, r, attemptID, api.OutcomeReleased, api.StatusQueued, attemptResult{err: reason}, "task.released")
}

func (s *Store) finish(ctx context.Context, r Runner, attemptID int64, outcome, status string, result attemptResult, kind string) (api.Task, error) {
	var taskID int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		a, err := liveAttempt(ctx, tx, r, attemptID)
		if err != nil {
			return err
		}
		taskID = a.taskID
		if err := s.endAttempt(ctx, tx, a, outcome, status, result); err != nil {
			return err
		}
		return s.event(ctx, tx, r.UserID, kind, eventRefs{project: a.projectID, task: a.taskID, runner: r.ID})
	})
	if err != nil {
		return api.Task{}, err
	}
	return s.taskByID(ctx, taskID)
}

// ExpireLeases requeues tasks whose runner stopped heartbeating. A task whose
// lease has run out maxExpiries times fails instead. It returns how many
// tasks went back to the queue.
func (s *Store) ExpireLeases(ctx context.Context, maxExpiries int) (requeued int, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `
			SELECT a.id, a.task_id, t.project_id, a.runner_id, t.lease_expiries
			FROM task_attempts a JOIN tasks t ON t.id = a.task_id
			WHERE a.outcome = 'running' AND a.lease_expires_at < ?`, s.now().UnixMilli())
		if err != nil {
			return err
		}
		type expired struct {
			attemptRow
			runnerID int64
			expiries int
		}
		var all []expired
		for rows.Next() {
			var e expired
			if err := rows.Scan(&e.id, &e.taskID, &e.projectID, &e.runnerID, &e.expiries); err != nil {
				rows.Close()
				return err
			}
			all = append(all, e)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		for _, e := range all {
			status, kind := api.StatusQueued, "task.expired"
			if e.expiries+1 >= maxExpiries {
				status, kind = api.StatusFailed, "task.failed"
			} else {
				requeued++
			}
			result := attemptResult{err: "the runner stopped responding"}
			if err := s.endAttempt(ctx, tx, e.attemptRow, api.OutcomeExpired, status, result); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE tasks SET lease_expiries = lease_expiries + 1 WHERE id = ?`, e.taskID); err != nil {
				return err
			}
			if err := s.event(ctx, tx, 0, kind, eventRefs{project: e.projectID, task: e.taskID, runner: e.runnerID}); err != nil {
				return err
			}
		}
		return nil
	})
	return requeued, err
}

// RetryTask queues a failed or canceled task again. Its creator and the
// project's owners and maintainers may retry it.
func (s *Store) RetryTask(ctx context.Context, actor User, owner, project string, number int64) (api.Task, error) {
	var id int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		p, err := findProject(ctx, tx, actor, owner, project)
		if err != nil {
			return err
		}
		var createdBy int64
		var status string
		err = tx.QueryRowContext(ctx,
			`SELECT id, status, created_by FROM tasks WHERE project_id = ? AND number = ?`,
			p.id, number).Scan(&id, &status, &createdBy)
		if errors.Is(err, sql.ErrNoRows) {
			return errorf(ErrNotFound, "no task %s#%d", p.ref, number)
		}
		if err != nil {
			return err
		}
		if createdBy != actor.ID && !canManageProjects(p.role) {
			return errorf(ErrForbidden, "only the task's creator or an owner or maintainer of %s can retry it", owner)
		}
		if status != api.StatusFailed && status != api.StatusCanceled {
			return errorf(ErrConflict, "%s#%d is %s; only failed or canceled tasks can be retried", p.ref, number, status)
		}
		if err := checkQueueLimit(ctx, tx, actor, p.id, createdBy, p.ref); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks SET status = 'queued', lease_expiries = 0, updated_at = ? WHERE id = ?`,
			s.now().UnixMilli(), id); err != nil {
			return err
		}
		return s.event(ctx, tx, actor.ID, "task.retried", eventRefs{project: p.id, task: id})
	})
	if err != nil {
		return api.Task{}, err
	}
	return s.taskByID(ctx, id)
}

type attemptRow struct {
	id, taskID, projectID int64
	hasRepo               bool // the runner was given a repository (liveAttempt only)
}

type attemptResult struct {
	summary, prURL, err string
}

// liveAttempt loads an attempt that belongs to this runner and is still
// running. Otherwise it explains why the runner should stop.
func liveAttempt(ctx context.Context, q querier, r Runner, attemptID int64) (attemptRow, error) {
	a := attemptRow{id: attemptID}
	var runnerID int64
	var outcome string
	err := q.QueryRowContext(ctx, `
		SELECT a.task_id, t.project_id, a.runner_id, a.outcome, a.github_repo_id IS NOT NULL
		FROM task_attempts a JOIN tasks t ON t.id = a.task_id
		WHERE a.id = ?`, attemptID).Scan(&a.taskID, &a.projectID, &runnerID, &outcome, &a.hasRepo)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && runnerID != r.ID) {
		return attemptRow{}, errorf(ErrNotFound, "no attempt %d for runner %s", attemptID, r.Ref)
	}
	if err != nil {
		return attemptRow{}, err
	}
	switch outcome {
	case api.OutcomeRunning:
		return a, nil
	case api.OutcomeCanceled:
		return attemptRow{}, errorf(ErrTaskCanceled, "the task was canceled")
	}
	return attemptRow{}, errorf(ErrLeaseLost, "this runner no longer holds the task (attempt %s)", outcome)
}

// endAttempt closes an attempt and moves its task to status.
func (s *Store) endAttempt(ctx context.Context, tx *sql.Tx, a attemptRow, outcome, status string, res attemptResult) error {
	now := s.now().UnixMilli()
	if _, err := tx.ExecContext(ctx, `
		UPDATE task_attempts SET outcome = ?, ended_at = ?, summary = ?, pr_url = ?, error = ?
		WHERE id = ?`, outcome, now, res.summary, res.prURL, res.err, a.id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx,
		`UPDATE tasks SET status = ?, current_attempt_id = NULL, updated_at = ? WHERE id = ?`,
		status, now, a.taskID)
	return err
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}
