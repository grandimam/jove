package store

// Scheduling decides which queued task a runner gets next, and when it gets
// none. The rules, in the order they apply:
//
//  1. Reach. Only tasks in projects the runner serves, in groups where its
//     owner can still run tasks. A public group's tasks go only to runners
//     with a sandbox, or started with --unsafe-no-sandbox (sandbox.go).
//  2. Tags. A runner with tags takes only tasks that share at least one of
//     them, plus untagged tasks unless it opted out. A runner without tags
//     takes any task.
//  3. Caps. A runner at one of its daily caps gets nothing until the cap
//     lifts. Caps count the attempts the runner started in the last 24 hours.
//  4. Priority. High before normal before low.
//  5. Turns. Within a priority, the task goes to the requester (whoever
//     created it) whose tasks in that project were claimed least recently.
//     Someone never served goes first. One person queueing 50 tasks takes
//     turns with everyone else rather than going first 50 times.
//  6. Age. Among one requester's tasks, the oldest goes first.

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"jove.run/jove/internal/api"
)

const (
	// capWindow is how far back a runner's daily caps look.
	capWindow = 24 * time.Hour

	maxTasksPerDayCap     = 10_000
	maxAgentMinutesCap    = 24 * 60 // a runner works on one task at a time
	maxQueuedPerRequester = 10_000
)

// pickTask chooses the task runner r claims next. It runs inside the claim
// transaction, so it must only use tx. It returns sql.ErrNoRows when no task
// fits or r is at a daily cap.
func pickTask(ctx context.Context, tx *sql.Tx, r Runner, now time.Time) (taskID, projectID int64, err error) {
	lim, err := limitsOf(ctx, tx, r.ID)
	if err != nil {
		return 0, 0, err
	}
	c, err := capOf(ctx, tx, r.ID, lim, now)
	if err != nil {
		return 0, 0, err
	}
	if c.capped() {
		return 0, 0, sql.ErrNoRows
	}
	// A requester's turn comes round by their latest claim in the project:
	// the smaller its attempt id, the longer they've waited. Attempt ids only
	// grow, so this is exact even when two claims share a millisecond.
	err = tx.QueryRowContext(ctx, `
		SELECT t.id, t.project_id
		FROM runners r
		JOIN runner_projects rp ON rp.runner_id = r.id
		JOIN tasks t ON t.project_id = rp.project_id
		JOIN projects p ON p.id = t.project_id
		LEFT JOIN memberships m ON m.group_id = p.owner_id AND m.user_id = r.user_id
		WHERE r.id = ?
		  AND t.status = 'queued'
		  AND (p.owner_id = r.user_id OR m.role IN ('owner', 'maintainer', 'member', 'contributor'))
		  AND `+sandboxGate+`
		  AND (json_array_length(r.tags) = 0
		       OR (r.include_untagged AND json_array_length(t.tags) = 0)
		       OR EXISTS (SELECT 1 FROM json_each(t.tags) tt JOIN json_each(r.tags) rt ON rt.value = tt.value))
		ORDER BY CASE t.priority WHEN 'high' THEN 0 WHEN 'normal' THEN 1 ELSE 2 END,
		         (SELECT COALESCE(MAX(a.id), 0)
		          FROM tasks x JOIN task_attempts a ON a.task_id = x.id
		          WHERE x.project_id = t.project_id AND x.created_by = t.created_by),
		         t.id
		LIMIT 1`, r.ID).Scan(&taskID, &projectID)
	return taskID, projectID, err
}

// RestingFor reports how long runner r must wait for its daily caps to let
// it take another task, or 0 if it isn't at a cap. A long poll uses it to
// wake when a cap lifts, which nothing else announces.
func (s *Store) RestingFor(ctx context.Context, r Runner) (time.Duration, error) {
	lim, err := limitsOf(ctx, s.db, r.ID)
	if err != nil || !lim.any() {
		return 0, err
	}
	now := s.now()
	c, err := capOf(ctx, s.db, r.ID, lim, now)
	if err != nil || !c.capped() {
		return 0, err
	}
	return max(c.until.Sub(now), time.Millisecond), nil
}

// runnerSettings is what a runner's owner declares about the work it takes.
type runnerSettings struct {
	tags            string // JSON array
	includeUntagged bool
	limits
}

// limits are a runner's daily caps; zero means no cap.
type limits struct {
	maxTasks, maxAgentMinutes int
}

func (l limits) any() bool { return l.maxTasks > 0 || l.maxAgentMinutes > 0 }

// settingsFrom validates what a registering runner asks for.
func settingsFrom(req api.RegisterRunnerRequest) (runnerSettings, error) {
	tags, err := normalizeTags(req.Tags, "runner")
	if err != nil {
		return runnerSettings{}, err
	}
	b, err := json.Marshal(tags)
	if err != nil {
		return runnerSettings{}, err
	}
	if req.MaxTasksPerDay < 0 || req.MaxTasksPerDay > maxTasksPerDayCap {
		return runnerSettings{}, errorf(ErrInvalid, "max tasks per day must be 0 (no cap) to %d", maxTasksPerDayCap)
	}
	if req.MaxAgentMinutesPerDay < 0 || req.MaxAgentMinutesPerDay > maxAgentMinutesCap {
		return runnerSettings{}, errorf(ErrInvalid, "max agent time per day must be 0 (no cap) to 24 hours")
	}
	return runnerSettings{
		tags: string(b),
		// Untagged tasks need nothing special, so a runner with tags still
		// takes them unless its owner says otherwise. Otherwise, once every
		// runner had tags, untagged work would wait with no one to take it.
		includeUntagged: req.IncludeUntagged == nil || *req.IncludeUntagged,
		limits:          limits{maxTasks: req.MaxTasksPerDay, maxAgentMinutes: req.MaxAgentMinutesPerDay},
	}, nil
}

func saveSettings(ctx context.Context, tx *sql.Tx, runnerID int64, rs runnerSettings) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE runners SET tags = ?, include_untagged = ?, max_tasks_per_day = ?, max_agent_minutes_per_day = ?
		WHERE id = ?`,
		rs.tags, rs.includeUntagged, rs.maxTasks, rs.maxAgentMinutes, runnerID)
	return err
}

func limitsOf(ctx context.Context, q querier, runnerID int64) (limits, error) {
	var l limits
	err := q.QueryRowContext(ctx,
		`SELECT max_tasks_per_day, max_agent_minutes_per_day FROM runners WHERE id = ?`, runnerID).Scan(&l.maxTasks, &l.maxAgentMinutes)
	return l, err
}

// dailyCap is where a runner stands against its caps.
type dailyCap struct {
	until time.Time // when the cap lifts; zero if the runner isn't at one
	by    string    // api.CapTasks or api.CapAgentTime
}

func (c dailyCap) capped() bool { return !c.until.IsZero() }

// capOf works out whether a runner is at a daily cap, and until when.
//
// Both caps look at the attempts the runner started in the last 24 hours.
// Each attempt counts once toward the task cap and in full toward the agent
// time cap (up to now, if it's still running). The caps are checked before a
// claim, so the task that reaches a cap still runs to the end.
func capOf(ctx context.Context, q querier, runnerID int64, lim limits, now time.Time) (dailyCap, error) {
	if !lim.any() {
		return dailyCap{}, nil
	}
	nowMS := now.UnixMilli()
	rows, err := q.QueryContext(ctx, `
		SELECT started_at, MAX(COALESCE(ended_at, ?) - started_at, 0)
		FROM task_attempts
		WHERE runner_id = ? AND started_at > ?
		ORDER BY started_at, id`, nowMS, runnerID, nowMS-capWindow.Milliseconds())
	if err != nil {
		return dailyCap{}, err
	}
	defer rows.Close()
	var starts, took []int64
	var used int64
	for rows.Next() {
		var start, d int64
		if err := rows.Scan(&start, &d); err != nil {
			return dailyCap{}, err
		}
		starts, took = append(starts, start), append(took, d)
		used += d
	}
	if err := rows.Err(); err != nil {
		return dailyCap{}, err
	}

	// A cap lifts once enough attempts have aged out of the window: the
	// moment the one that brings the runner back under starts its 25th hour.
	var c dailyCap
	lift := func(start int64, by string) {
		if until := msTime(start).Add(capWindow); until.After(c.until) {
			c = dailyCap{until: until, by: by}
		}
	}
	if n := len(starts); lim.maxTasks > 0 && n >= lim.maxTasks {
		lift(starts[n-lim.maxTasks], api.CapTasks)
	}
	if maxMS := int64(lim.maxAgentMinutes) * time.Minute.Milliseconds(); maxMS > 0 && used >= maxMS {
		for i := range took {
			if used -= took[i]; used < maxMS {
				lift(starts[i], api.CapAgentTime)
				break
			}
		}
	}
	return c, nil
}

// checkQueueLimit refuses to queue another of creator's tasks in a project
// when they already have as many queued there as its group allows.
func checkQueueLimit(ctx context.Context, tx *sql.Tx, actor User, projectID, creatorID int64, ref string) error {
	var limit, queued int
	var handle string
	err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(g.max_queued_per_requester, 0), o.handle,
		       (SELECT COUNT(*) FROM tasks t WHERE t.project_id = p.id AND t.created_by = o.id AND t.status = 'queued')
		FROM projects p
		JOIN owners o ON o.id = ?
		LEFT JOIN groups g ON g.owner_id = p.owner_id
		WHERE p.id = ?`, creatorID, projectID).Scan(&limit, &handle, &queued)
	if err != nil || limit == 0 || queued < limit {
		return err
	}
	who := handle + " already has"
	if creatorID == actor.ID {
		who = "you already have"
	}
	return errorf(ErrConflict, "%s %d tasks queued in %s, the most its group allows at once; one has to start first", who, queued, ref)
}
