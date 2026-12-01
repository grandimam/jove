package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/naming"
)

const (
	maxAgentLen       = 40
	maxRunnerProjects = 20
	tokenPrefix       = "jr_"

	// defaultOnlineWindow is how long a runner without an open poll counts as
	// online after it was last heard from. See SetOnlineWindow.
	defaultOnlineWindow = 45 * time.Second
)

// SetOnlineWindow sets how long a busy runner (one without an open poll)
// counts as online after its last heartbeat. A couple of heartbeat intervals
// is right: long enough to ride out one lost beat, short enough that a
// crashed runner disappears from the board quickly.
func (s *Store) SetOnlineWindow(d time.Duration) { s.onlineWindow = d }

// RunnerPolling records that a runner opened (true) or closed (false) a poll.
func (s *Store) RunnerPolling(ctx context.Context, r Runner, polling bool) error {
	now := s.now().UnixMilli()
	since := any(nil)
	if polling {
		since = now
	}
	_, err := s.db.ExecContext(ctx, `UPDATE runners SET polling_since = ?, last_seen_at = ? WHERE id = ?`, since, now, r.ID)
	return err
}

// ClearPolling forgets every open poll; call it when a server starts, since
// polls never outlive the process that held them.
func (s *Store) ClearPolling(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runners SET polling_since = NULL WHERE polling_since IS NOT NULL`)
	return err
}

// Runner is an authenticated runner process.
type Runner struct {
	ID     int64
	UserID int64
	Ref    string // user/runner
}

// RegisterRunner creates the actor's runner with this name, or replaces it if
// it exists. Replacing issues a new token, so the old process is shut out, and
// requeues whatever the old process was working on.
func (s *Store) RegisterRunner(ctx context.Context, actor User, req api.RegisterRunnerRequest) (api.Runner, string, error) {
	if err := naming.ValidateHandle(req.Name); err != nil {
		return api.Runner{}, "", errorf(ErrInvalid, "runner name: %v", err)
	}
	agent := strings.TrimSpace(req.Agent)
	if agent == "" || len(agent) > maxAgentLen {
		return api.Runner{}, "", errorf(ErrInvalid, "agent must be 1-%d characters", maxAgentLen)
	}
	if len(req.Projects) == 0 {
		return api.Runner{}, "", errorf(ErrInvalid, "a runner must serve at least one project")
	}
	if len(req.Projects) > maxRunnerProjects {
		return api.Runner{}, "", errorf(ErrInvalid, "a runner can serve at most %d projects", maxRunnerProjects)
	}
	settings, err := settingsFrom(req)
	if err != nil {
		return api.Runner{}, "", err
	}
	sandbox, err := sandboxFrom(req)
	if err != nil {
		return api.Runner{}, "", err
	}
	token, hash, err := newToken()
	if err != nil {
		return api.Runner{}, "", err
	}

	var runnerID int64
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var projectIDs []int64
		for _, ref := range req.Projects {
			owner, name, err := naming.ParseProject(ref)
			if err != nil {
				return errorf(ErrInvalid, "%v", err)
			}
			p, err := findProject(ctx, tx, actor, owner, name)
			if err != nil {
				return err
			}
			if !canRunTasks(p.role) {
				return errorf(ErrForbidden, "your role in %s (%s) can't run tasks", owner, p.role)
			}
			projectIDs = append(projectIDs, p.id)
		}

		now := s.now().UnixMilli()
		err := tx.QueryRowContext(ctx, `SELECT id FROM runners WHERE user_id = ? AND name = ?`, actor.ID, req.Name).Scan(&runnerID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			res, err := tx.ExecContext(ctx,
				`INSERT INTO runners (user_id, name, agent, token_hash, created_at, last_seen_at) VALUES (?, ?, ?, ?, ?, ?)`,
				actor.ID, req.Name, agent, hash, now, now)
			if err != nil {
				return err
			}
			if runnerID, err = res.LastInsertId(); err != nil {
				return err
			}
		case err != nil:
			return err
		default:
			if _, err := tx.ExecContext(ctx,
				`UPDATE runners SET agent = ?, token_hash = ?, last_seen_at = ? WHERE id = ?`,
				agent, hash, now, runnerID); err != nil {
				return err
			}
			if err := s.releaseRunnerTasks(ctx, tx, runnerID, actor.ID, "runner restarted"); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM runner_projects WHERE runner_id = ?`, runnerID); err != nil {
				return err
			}
		}
		for _, pid := range projectIDs {
			if _, err := tx.ExecContext(ctx,
				`INSERT OR IGNORE INTO runner_projects (runner_id, project_id) VALUES (?, ?)`, runnerID, pid); err != nil {
				return err
			}
		}
		if err := saveSettings(ctx, tx, runnerID, settings); err != nil {
			return err
		}
		return saveSandbox(ctx, tx, runnerID, sandbox)
	})
	if err != nil {
		return api.Runner{}, "", err
	}
	runners, err := s.queryRunners(ctx, actor.ID, true, `r.id = ?`, runnerID)
	if err != nil {
		return api.Runner{}, "", err
	}
	return runners[0], token, nil
}

// releaseRunnerTasks puts every task the runner holds back in the queue.
func (s *Store) releaseRunnerTasks(ctx context.Context, tx *sql.Tx, runnerID, actorID int64, reason string) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT a.id, a.task_id, t.project_id
		FROM task_attempts a JOIN tasks t ON t.id = a.task_id
		WHERE a.runner_id = ? AND a.outcome = 'running'`, runnerID)
	if err != nil {
		return err
	}
	var held []attemptRow
	for rows.Next() {
		var a attemptRow
		if err := rows.Scan(&a.id, &a.taskID, &a.projectID); err != nil {
			rows.Close()
			return err
		}
		held = append(held, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, a := range held {
		if err := s.endAttempt(ctx, tx, a, api.OutcomeReleased, api.StatusQueued, attemptResult{err: reason}); err != nil {
			return err
		}
		if err := s.event(ctx, tx, actorID, "task.released", eventRefs{project: a.projectID, task: a.taskID, runner: runnerID}); err != nil {
			return err
		}
	}
	return nil
}

// RunnerByToken authenticates a runner and records that it was seen.
func (s *Store) RunnerByToken(ctx context.Context, token string) (Runner, error) {
	if !strings.HasPrefix(token, tokenPrefix) {
		return Runner{}, errorf(ErrUnauthorized, "missing or malformed runner token")
	}
	var r Runner
	err := s.tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `
			SELECT r.id, r.user_id, u.handle || '/' || r.name
			FROM runners r JOIN owners u ON u.id = r.user_id
			WHERE r.token_hash = ?`, hashToken(token)).Scan(&r.ID, &r.UserID, &r.Ref)
		if errors.Is(err, sql.ErrNoRows) {
			return errorf(ErrUnauthorized, "unknown runner token; another runner with the same name may have replaced this one")
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE runners SET last_seen_at = ? WHERE id = ?`, s.now().UnixMilli(), r.ID)
		return err
	})
	return r, err
}

// ListRunners returns the actor's own runners.
func (s *Store) ListRunners(ctx context.Context, actor User) ([]api.Runner, error) {
	return s.queryRunners(ctx, actor.ID, true, `r.user_id = ?`, actor.ID)
}

// ProjectRunners returns every runner serving a project: the pooled capacity.
// It doesn't reveal which other projects those runners serve, or other
// people's caps.
func (s *Store) ProjectRunners(ctx context.Context, actor User, owner, project string) ([]api.Runner, error) {
	p, err := findProject(ctx, s.db, actor, owner, project)
	if err != nil {
		return nil, err
	}
	return s.queryRunners(ctx, actor.ID, false, `r.id IN (SELECT runner_id FROM runner_projects WHERE project_id = ?)`, p.id)
}

// queryRunners lists runners as viewer sees them: everyone sees what a runner
// takes and whether it's resting at a cap, only its owner sees the caps.
func (s *Store) queryRunners(ctx context.Context, viewer int64, withProjects bool, filter string, args ...any) ([]api.Runner, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.id, u.handle || '/' || r.name, r.agent, r.created_at, r.last_seen_at, r.polling_since IS NOT NULL,
		       r.user_id, r.tags, r.include_untagged, r.max_tasks_per_day, r.max_agent_minutes_per_day,
		       r.sandbox, r.unsafe_no_sandbox,
		       COALESCE((
		           SELECT po.handle || '/' || p.name || '#' || t.number
		           FROM task_attempts a
		           JOIN tasks t ON t.id = a.task_id
		           JOIN projects p ON p.id = t.project_id
		           JOIN owners po ON po.id = p.owner_id
		           WHERE a.runner_id = r.id AND a.outcome = 'running'
		           LIMIT 1), '')
		FROM runners r JOIN owners u ON u.id = r.user_id
		WHERE `+filter+`
		ORDER BY u.handle, r.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runners := []api.Runner{}
	var ids []int64
	var lims []limits
	now := s.now()
	for rows.Next() {
		var r api.Runner
		var id, created, owner int64
		var seen sql.NullInt64
		var polling bool
		var tags string
		var lim limits
		if err := rows.Scan(&id, &r.Name, &r.Agent, &created, &seen, &polling,
			&owner, &tags, &r.IncludeUntagged, &lim.maxTasks, &lim.maxAgentMinutes,
			&r.Sandbox, &r.UnsafeNoSandbox, &r.Current); err != nil {
			return nil, err
		}
		r.CreatedAt = msTime(created)
		r.Online = polling
		if seen.Valid {
			t := msTime(seen.Int64)
			r.LastSeenAt = &t
			r.Online = r.Online || now.Sub(t) < s.onlineWindow
		}
		if err := json.Unmarshal([]byte(tags), &r.Tags); err != nil {
			return nil, fmt.Errorf("runner %d: bad tags %q: %w", id, tags, err)
		}
		if owner == viewer {
			r.MaxTasksPerDay, r.MaxAgentMinutesPerDay = lim.maxTasks, lim.maxAgentMinutes
		}
		runners = append(runners, r)
		ids = append(ids, id)
		lims = append(lims, lim)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i, id := range ids {
		c, err := capOf(ctx, s.db, id, lims[i], now)
		if err != nil {
			return nil, err
		}
		if c.capped() {
			runners[i].CappedUntil, runners[i].CappedBy = &c.until, c.by
		}
	}
	if !withProjects {
		return runners, nil
	}
	for i, id := range ids {
		projects, err := s.runnerProjects(ctx, id)
		if err != nil {
			return nil, err
		}
		runners[i].Projects = projects
	}
	return runners, nil
}

func (s *Store) runnerProjects(ctx context.Context, runnerID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT po.handle || '/' || p.name
		FROM runner_projects rp
		JOIN projects p ON p.id = rp.project_id
		JOIN owners po ON po.id = p.owner_id
		WHERE rp.runner_id = ?
		ORDER BY 1`, runnerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	projects := []string{}
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			return nil, err
		}
		projects = append(projects, ref)
	}
	return projects, rows.Err()
}

// Requesters ask for work without running it; viewers must join first.
func canRunTasks(role string) bool {
	switch role {
	case api.RoleOwner, api.RoleMaintainer, api.RoleMember, api.RoleContributor:
		return true
	}
	return false
}

func newToken() (token string, hash []byte, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	token = tokenPrefix + base64.RawURLEncoding.EncodeToString(b)
	return token, hashToken(token), nil
}

func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}
