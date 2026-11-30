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

// ClaimTask hands the runner the next queued task it may run, or reports
// false if there is none. Order: high priority first, then oldest first.
//
// The membership check is repeated here, not just at registration, so a
// runner stops getting a group's tasks as soon as its owner leaves the group.
func (s *Store) ClaimTask(ctx context.Context, r Runner, lease time.Duration) (api.Claim, bool, error) {
	var claim api.Claim
	var taskID int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var projectID int64
		err := tx.QueryRowContext(ctx, `
			SELECT t.id, t.project_id
			FROM tasks t
			JOIN runner_projects rp ON rp.project_id = t.project_id AND rp.runner_id = ?
			JOIN projects p ON p.id = t.project_id
			LEFT JOIN memberships m ON m.group_id = p.owner_id AND m.user_id = ?
			WHERE t.status = 'queued'
			  AND (p.owner_id = ? OR m.role IN ('owner', 'maintainer', 'member', 'contributor'))
			ORDER BY CASE t.priority WHEN 'high' THEN 0 WHEN 'normal' THEN 1 ELSE 2 END, t.id
			LIMIT 1`, r.ID, r.UserID, r.UserID).Scan(&taskID, &projectID)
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
		res, err := tx.ExecContext(ctx, `
			INSERT INTO task_attempts (task_id, number, runner_id, started_at, lease_expires_at)
			VALUES (?, ?, ?, ?, ?)`, taskID, claim.Attempt, r.ID, now.UnixMilli(), expires.UnixMilli())
		if err != nil {
			return err
		}
		if claim.AttemptID, err = res.LastInsertId(); err != nil {
			return err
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
		return api.Claim{}, false, err
	}
	claim.Task, err = s.taskByID(ctx, taskID)
	return claim, err == nil, err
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

// CompleteAttempt records success. With a pull request the task goes to
// review; without one it's done.
func (s *Store) CompleteAttempt(ctx context.Context, r Runner, attemptID int64, req api.CompleteRequest) (api.Task, error) {
	summary := clip(strings.TrimSpace(req.Summary), maxResultLen)
	prURL := strings.TrimSpace(req.PRURL)
	if prURL != "" && !strings.HasPrefix(prURL, "https://") && !strings.HasPrefix(prURL, "http://") {
		return api.Task{}, errorf(ErrInvalid, "pr_url %q should be an http(s) URL", prURL)
	}
	status := api.StatusDone
	if prURL != "" {
		status = api.StatusReview
	}
	return s.finish(ctx, r, attemptID, api.OutcomeSucceeded, status, attemptResult{summary: summary, prURL: prURL}, "task.completed")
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
		SELECT a.task_id, t.project_id, a.runner_id, a.outcome
		FROM task_attempts a JOIN tasks t ON t.id = a.task_id
		WHERE a.id = ?`, attemptID).Scan(&a.taskID, &a.projectID, &runnerID, &outcome)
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
