// Package store persists jove's data in SQLite and enforces who may do what.
package store

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/naming"
)

const (
	maxDisplayNameLen = 100
	maxRepoURLLen     = 500
	maxTitleLen       = 200
	maxSpecLen        = 64 << 10
	maxTags           = 10
)

// Error kinds. Match them with errors.Is; the error's message is safe to show
// to whoever made the request.
var (
	ErrNotFound     = errors.New("not found")
	ErrConflict     = errors.New("conflict")
	ErrInvalid      = errors.New("invalid")
	ErrForbidden    = errors.New("forbidden")
	ErrUnauthorized = errors.New("unauthorized")
	ErrLeaseLost    = errors.New("lease lost")    // the runner no longer holds the task
	ErrTaskCanceled = errors.New("task canceled") // the task was canceled mid-run
)

type userError struct {
	kind error
	msg  string
}

func (e *userError) Error() string { return e.msg }
func (e *userError) Unwrap() error { return e.kind }

func errorf(kind error, format string, a ...any) error {
	return &userError{kind: kind, msg: fmt.Sprintf(format, a...)}
}

// User identifies the person making a request.
type User struct {
	ID     int64
	Handle string
}

type Store struct {
	db           *sql.DB
	path         string  // "" for a :memory: database
	keep         *sql.DB // holds a :memory: database open; nil for a file
	now          func() time.Time
	onlineWindow time.Duration
}

// memoryDBs numbers the :memory: databases this process opens.
var memoryDBs atomic.Int64

//go:embed migrations/*.sql
var migrations embed.FS

// Open opens (creating if needed) the SQLite database at path and brings its
// schema up to date. Pass ":memory:" for a throwaway database.
func Open(ctx context.Context, path string) (*Store, error) {
	pragmas := "_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	dsn := "file:" + path + "?" + pragmas + "&_pragma=journal_mode(WAL)"
	memory := path == ":memory:"
	if memory {
		// A memory database lasts only while a connection to it is open,
		// and database/sql replaces a connection whose query a canceled
		// request interrupted. So each store's memory database has a name
		// its connections share, and an extra connection holds it open.
		dsn = fmt.Sprintf("file:jove-memory-%d?mode=memory&cache=shared&%s", memoryDBs.Add(1), pragmas)
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite allows one writer at a time. A single connection serializes
	// access without SQLITE_BUSY errors. Because of this, code inside a
	// transaction must only use the *sql.Tx.
	db.SetMaxOpenConns(1)

	s := &Store{db: db, now: time.Now, onlineWindow: defaultOnlineWindow}
	if memory {
		// The connection Ping opens stays in keep's pool, idle.
		if s.keep, err = sql.Open("sqlite", dsn); err == nil {
			err = s.keep.PingContext(ctx)
		}
		if err != nil {
			s.Close()
			return nil, fmt.Errorf("opening a memory database: %w", err)
		}
	} else {
		s.path = path
	}
	if err := s.migrate(ctx); err != nil {
		s.Close()
		return nil, fmt.Errorf("migrating %s: %w", path, err)
	}
	return s, nil
}

func (s *Store) Close() error {
	err := s.db.Close()
	if s.keep != nil {
		s.keep.Close()
	}
	return err
}

// Path is the database's file, or "" for a :memory: database.
func (s *Store) Path() string { return s.path }

// SetClock replaces the store's clock, which decides timestamps, leases and
// daily caps. Tests use it to move time along; set it before using the store.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    TEXT    PRIMARY KEY,
		applied_at INTEGER NOT NULL
	)`); err != nil {
		return err
	}
	entries, err := fs.ReadDir(migrations, "migrations") // sorted by filename
	if err != nil {
		return err
	}
	for _, e := range entries {
		version := strings.TrimSuffix(e.Name(), ".sql")
		body, err := migrations.ReadFile("migrations/" + e.Name())
		if err != nil {
			return err
		}
		err = s.tx(ctx, func(tx *sql.Tx) error {
			var applied int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, version).Scan(&applied); err != nil || applied > 0 {
				return err
			}
			if _, err := tx.ExecContext(ctx, string(body)); err != nil {
				return fmt.Errorf("%s: %w", e.Name(), err)
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, version, s.now().UnixMilli())
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// EnsureUser returns the user with this handle, creating it if needed.
// Until sign-in exists, the server acts as a single dev user created this way.
func (s *Store) EnsureUser(ctx context.Context, handle string) (User, error) {
	if err := naming.ValidateHandle(handle); err != nil {
		return User{}, errorf(ErrInvalid, "%v", err)
	}
	u := User{Handle: handle}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var kind string
		err := tx.QueryRowContext(ctx, `SELECT id, kind FROM owners WHERE handle = ?`, handle).Scan(&u.ID, &kind)
		switch {
		case err == nil && kind != "user":
			return errorf(ErrConflict, "%q is a group, not a user", handle)
		case err == nil:
			return nil
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		if u.ID, err = s.insertOwner(ctx, tx, handle, "user", ""); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO users (owner_id) VALUES (?)`, u.ID)
		return err
	})
	return u, err
}

func (s *Store) insertOwner(ctx context.Context, tx *sql.Tx, handle, kind, displayName string) (int64, error) {
	res, err := tx.ExecContext(ctx,
		`INSERT INTO owners (handle, kind, display_name, created_at) VALUES (?, ?, ?, ?)`,
		handle, kind, displayName, s.now().UnixMilli())
	if isUnique(err) {
		return 0, errorf(ErrConflict, "handle %q is already taken", handle)
	}
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// CreateGroup creates a group with the actor as its owner.
func (s *Store) CreateGroup(ctx context.Context, actor User, req api.CreateGroupRequest) (api.Group, error) {
	if err := naming.ValidateHandle(req.Handle); err != nil {
		return api.Group{}, errorf(ErrInvalid, "%v", err)
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if utf8.RuneCountInString(displayName) > maxDisplayNameLen {
		return api.Group{}, errorf(ErrInvalid, "display name is longer than %d characters", maxDisplayNameLen)
	}
	var id int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if id, err = s.insertOwner(ctx, tx, req.Handle, "group", displayName); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO groups (owner_id, created_by, primary_owner_id) VALUES (?, ?, ?)`, id, actor.ID, actor.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO memberships (group_id, user_id, role, created_at) VALUES (?, ?, ?, ?)`,
			id, actor.ID, api.RoleOwner, s.now().UnixMilli()); err != nil {
			return err
		}
		return s.event(ctx, tx, actor.ID, "group.created", eventRefs{owner: id})
	})
	if err != nil {
		return api.Group{}, err
	}
	groups, err := s.queryGroups(ctx, actor, `AND m.group_id = ?`, id)
	if err != nil {
		return api.Group{}, err
	}
	return groups[0], nil
}

// ListGroups returns the groups the actor belongs to.
func (s *Store) ListGroups(ctx context.Context, actor User) ([]api.Group, error) {
	return s.queryGroups(ctx, actor, "")
}

func (s *Store) queryGroups(ctx context.Context, actor User, filter string, args ...any) ([]api.Group, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT o.id, o.handle, o.display_name, g.visibility, g.join_policy, m.role, COALESCE(po.handle, ''), o.created_at,
		       g.description, g.max_queued_per_requester,
		       (SELECT COUNT(*) FROM memberships x WHERE x.group_id = o.id),
		       (SELECT COUNT(*) FROM projects p WHERE p.owner_id = o.id)
		FROM memberships m
		JOIN groups g ON g.owner_id = m.group_id
		JOIN owners o ON o.id = m.group_id
		LEFT JOIN owners po ON po.id = g.primary_owner_id
		WHERE m.user_id = ? `+filter+`
		ORDER BY o.handle`, append([]any{actor.ID}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []api.Group{}
	var ids []int64
	for rows.Next() {
		var g api.Group
		var id, created int64
		if err := rows.Scan(&id, &g.Handle, &g.DisplayName, &g.Visibility, &g.JoinPolicy, &g.Role, &g.PrimaryOwner, &created,
			&g.Description, &g.MaxQueuedPerRequester, &g.Members, &g.Projects); err != nil {
			return nil, err
		}
		g.CreatedAt = msTime(created)
		groups = append(groups, g)
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	people, err := s.groupPeople(ctx, ids, facepile)
	for i := range groups {
		groups[i].People = orEmpty(people[ids[i]])
	}
	return groups, err
}

// CreateProject creates a project in the actor's own namespace or in a group
// where they are an owner or maintainer.
func (s *Store) CreateProject(ctx context.Context, actor User, req api.CreateProjectRequest) (api.Project, error) {
	if req.Owner == "" {
		return api.Project{}, errorf(ErrInvalid, "owner is required")
	}
	if err := naming.ValidateProjectName(req.Name); err != nil {
		return api.Project{}, errorf(ErrInvalid, "%v", err)
	}
	repo := strings.TrimSpace(req.RepoURL)
	if err := validateRepoURL(repo); err != nil {
		return api.Project{}, err
	}
	var p api.Project
	err := s.tx(ctx, func(tx *sql.Tx) error {
		ownerID, role, err := roleIn(ctx, tx, actor, req.Owner)
		if err != nil {
			return err
		}
		if !canManageProjects(role) {
			return errorf(ErrForbidden, "only owners and maintainers of %s can create projects", req.Owner)
		}
		now := s.now().UnixMilli()
		res, err := tx.ExecContext(ctx,
			`INSERT INTO projects (owner_id, name, repo_url, created_by, created_at) VALUES (?, ?, ?, ?, ?)`,
			ownerID, req.Name, repo, actor.ID, now)
		if isUnique(err) {
			return errorf(ErrConflict, "project %s/%s already exists", req.Owner, req.Name)
		}
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		p = api.Project{Owner: req.Owner, Name: req.Name, RepoURL: repo, CreatedAt: msTime(now)}
		return s.event(ctx, tx, actor.ID, "project.created", eventRefs{owner: ownerID, project: id})
	})
	return p, err
}

// ListProjects returns the projects under owner, or every project the actor
// can see when owner is empty.
func (s *Store) ListProjects(ctx context.Context, actor User, owner string) ([]api.Project, error) {
	query := `
		SELECT o.handle, p.name, p.repo_url, p.github_repo, p.created_at
		FROM projects p
		JOIN owners o ON o.id = p.owner_id
		WHERE (p.owner_id = ? OR p.owner_id IN (SELECT group_id FROM memberships WHERE user_id = ?))`
	args := []any{actor.ID, actor.ID}
	if owner != "" {
		// roleIn decides visibility, including public groups the actor hasn't joined.
		ownerID, _, err := roleIn(ctx, s.db, actor, owner)
		if err != nil {
			return nil, err
		}
		query = `
			SELECT o.handle, p.name, p.repo_url, p.github_repo, p.created_at
			FROM projects p JOIN owners o ON o.id = p.owner_id
			WHERE p.owner_id = ?`
		args = []any{ownerID}
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY o.handle, p.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	projects := []api.Project{}
	for rows.Next() {
		var p api.Project
		var created int64
		if err := rows.Scan(&p.Owner, &p.Name, &p.RepoURL, &p.GitHubRepo, &created); err != nil {
			return nil, err
		}
		p.CreatedAt = msTime(created)
		projects = append(projects, p)
	}
	return projects, rows.Err()
}

// CreateTask queues a new task. Tasks are numbered per project.
func (s *Store) CreateTask(ctx context.Context, actor User, owner, project string, req api.CreateTaskRequest) (api.Task, error) {
	req, err := normalizeTask(req)
	if err != nil {
		return api.Task{}, err
	}
	var number int64
	err = s.tx(ctx, func(tx *sql.Tx) error {
		p, err := findProject(ctx, tx, actor, owner, project)
		if err != nil {
			return err
		}
		if !canAddTasks(p.role) {
			return errorf(ErrForbidden, "your role in %s (%s) can't add tasks; ask a maintainer", owner, p.role)
		}
		if err := checkQueueLimit(ctx, tx, actor, p.id, actor.ID, p.ref); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx,
			`UPDATE projects SET next_task_number = next_task_number + 1 WHERE id = ? RETURNING next_task_number - 1`,
			p.id).Scan(&number); err != nil {
			return err
		}
		tags, err := json.Marshal(req.Tags)
		if err != nil {
			return err
		}
		now := s.now().UnixMilli()
		res, err := tx.ExecContext(ctx, `
			INSERT INTO tasks (project_id, number, title, spec, tags, priority, created_by, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.id, number, req.Title, req.Spec, string(tags), req.Priority, actor.ID, now, now)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		return s.event(ctx, tx, actor.ID, "task.created", eventRefs{project: p.id, task: id})
	})
	if err != nil {
		return api.Task{}, err
	}
	d, err := s.GetTask(ctx, actor, owner, project, number)
	return d.Task, err
}

// ListTasks returns a project's tasks in number order, optionally filtered by
// status. Specs are left out to keep lists small.
func (s *Store) ListTasks(ctx context.Context, actor User, owner, project, status string) ([]api.Task, error) {
	if status != "" && !slices.Contains(api.Statuses, status) {
		return nil, errorf(ErrInvalid, "unknown status %q (want one of %s)", status, strings.Join(api.Statuses, ", "))
	}
	p, err := findProject(ctx, s.db, actor, owner, project)
	if err != nil {
		return nil, err
	}
	query := taskQuery(false) + ` WHERE t.project_id = ?`
	args := []any{p.id}
	if status != "" {
		query += ` AND t.status = ?`
		args = append(args, status)
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY t.number`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tasks := []api.Task{}
	for rows.Next() {
		var t api.Task
		if _, err := scanTask(rows, &t); err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	return tasks, rows.Err()
}

// GetTask returns one task with its spec and history.
func (s *Store) GetTask(ctx context.Context, actor User, owner, project string, number int64) (api.TaskDetail, error) {
	p, err := findProject(ctx, s.db, actor, owner, project)
	if err != nil {
		return api.TaskDetail{}, err
	}
	var d api.TaskDetail
	row := s.db.QueryRowContext(ctx, taskQuery(true)+` WHERE t.project_id = ? AND t.number = ?`, p.id, number)
	id, err := scanTask(row, &d.Task)
	if errors.Is(err, sql.ErrNoRows) {
		return api.TaskDetail{}, errorf(ErrNotFound, "no task %s#%d", p.ref, number)
	}
	if err != nil {
		return api.TaskDetail{}, err
	}
	if d.AttemptLog, err = s.attempts(ctx, id); err != nil {
		return api.TaskDetail{}, err
	}
	d.History, err = s.history(ctx, id)
	if err == nil {
		err = s.reviewDetail(ctx, actor, p, id, &d)
	}
	return d, err
}

func (s *Store) attempts(ctx context.Context, taskID int64) ([]api.Attempt, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.number, ru.handle || '/' || r.name, a.outcome, a.started_at, a.ended_at, a.summary, a.pr_url, a.error, a.diff, a.diff_truncated
		FROM task_attempts a
		JOIN runners r ON r.id = a.runner_id
		JOIN owners ru ON ru.id = r.user_id
		WHERE a.task_id = ?
		ORDER BY a.number`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	attempts := []api.Attempt{}
	for rows.Next() {
		var a api.Attempt
		var started int64
		var ended sql.NullInt64
		if err := rows.Scan(&a.Number, &a.Runner, &a.Outcome, &started, &ended, &a.Summary, &a.PRURL, &a.Error, &a.Diff, &a.DiffTruncated); err != nil {
			return nil, err
		}
		a.StartedAt = msTime(started)
		if ended.Valid {
			t := msTime(ended.Int64)
			a.EndedAt = &t
		}
		attempts = append(attempts, a)
	}
	return attempts, rows.Err()
}

func (s *Store) history(ctx context.Context, taskID int64) ([]api.Event, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.at, COALESCE(a.handle, ''), COALESCE(ru.handle || '/' || r.name, ''), e.kind
		FROM events e
		LEFT JOIN owners a ON a.id = e.actor_id
		LEFT JOIN runners r ON r.id = e.runner_id
		LEFT JOIN owners ru ON ru.id = r.user_id
		WHERE e.task_id = ?
		ORDER BY e.id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []api.Event{}
	for rows.Next() {
		var e api.Event
		var at int64
		if err := rows.Scan(&at, &e.Actor, &e.Runner, &e.Kind); err != nil {
			return nil, err
		}
		e.At = msTime(at)
		events = append(events, e)
	}
	return events, rows.Err()
}

// CancelTask cancels a task that hasn't finished. Its creator and the
// project's owners and maintainers may cancel it.
func (s *Store) CancelTask(ctx context.Context, actor User, owner, project string, number int64) (api.Task, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		p, err := findProject(ctx, tx, actor, owner, project)
		if err != nil {
			return err
		}
		var id, createdBy int64
		var status string
		var attemptID sql.NullInt64
		err = tx.QueryRowContext(ctx,
			`SELECT id, status, created_by, current_attempt_id FROM tasks WHERE project_id = ? AND number = ?`,
			p.id, number).Scan(&id, &status, &createdBy, &attemptID)
		if errors.Is(err, sql.ErrNoRows) {
			return errorf(ErrNotFound, "no task %s#%d", p.ref, number)
		}
		if err != nil {
			return err
		}
		if createdBy != actor.ID && !canManageProjects(p.role) {
			return errorf(ErrForbidden, "only the task's creator or an owner or maintainer of %s can cancel it", owner)
		}
		switch status {
		case api.StatusQueued, api.StatusRunning, api.StatusReview:
		default:
			return errorf(ErrConflict, "%s#%d is already %s", p.ref, number, status)
		}
		now := s.now().UnixMilli()
		if attemptID.Valid {
			// The runner finds out on its next heartbeat and stops.
			if _, err := tx.ExecContext(ctx,
				`UPDATE task_attempts SET outcome = ?, ended_at = ? WHERE id = ?`,
				api.OutcomeCanceled, now, attemptID.Int64); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks SET status = ?, current_attempt_id = NULL, updated_at = ? WHERE id = ?`,
			api.StatusCanceled, now, id); err != nil {
			return err
		}
		return s.event(ctx, tx, actor.ID, "task.canceled", eventRefs{project: p.id, task: id})
	})
	if err != nil {
		return api.Task{}, err
	}
	d, err := s.GetTask(ctx, actor, owner, project, number)
	return d.Task, err
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// roleIn resolves an owner handle and returns the actor's role there: owner of
// their own namespace, their membership role in a group, or viewer for a
// public group they haven't joined (the actor may be anonymous). Namespaces
// the actor can't see report ErrNotFound, so private groups don't leak.
func roleIn(ctx context.Context, q querier, actor User, handle string) (ownerID int64, role string, err error) {
	var kind string
	var member, visibility sql.NullString
	err = q.QueryRowContext(ctx, `
		SELECT o.id, o.kind, m.role, g.visibility
		FROM owners o
		LEFT JOIN memberships m ON m.group_id = o.id AND m.user_id = ?
		LEFT JOIN groups g ON g.owner_id = o.id
		WHERE o.handle = ?`, actor.ID, handle).Scan(&ownerID, &kind, &member, &visibility)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return 0, "", err
	case kind == "user" && actor.ID != 0 && ownerID == actor.ID:
		return ownerID, api.RoleOwner, nil
	case kind == "group" && member.Valid:
		return ownerID, member.String, nil
	case kind == "group" && visibility.String == "public":
		return ownerID, api.RoleViewer, nil
	}
	return 0, "", errorf(ErrNotFound, "no user or group named %q", handle)
}

type projectRow struct {
	id   int64
	ref  string // owner/name
	role string // the actor's role in the owning namespace
}

func findProject(ctx context.Context, q querier, actor User, owner, name string) (projectRow, error) {
	ownerID, role, err := roleIn(ctx, q, actor, owner)
	if err != nil {
		return projectRow{}, err
	}
	p := projectRow{ref: owner + "/" + name, role: role}
	err = q.QueryRowContext(ctx, `SELECT id FROM projects WHERE owner_id = ? AND name = ?`, ownerID, name).Scan(&p.id)
	if errors.Is(err, sql.ErrNoRows) {
		return projectRow{}, errorf(ErrNotFound, "no project %s", p.ref)
	}
	return p, err
}

func canManageProjects(role string) bool {
	return role == api.RoleOwner || role == api.RoleMaintainer
}

// Contributors bring capacity but don't add work, and viewers only look.
func canAddTasks(role string) bool {
	switch role {
	case api.RoleOwner, api.RoleMaintainer, api.RoleMember, api.RoleRequester:
		return true
	}
	return false
}

// taskQuery selects the columns scanTask reads. Specs can be large, so
// lists leave them out.
func taskQuery(withSpec bool) string {
	spec := "''"
	if withSpec {
		spec = "t.spec"
	}
	return `
		SELECT t.id, po.handle || '/' || p.name, t.number, t.title, ` + spec + `, t.tags, t.priority, t.status,
		       u.handle, t.created_at, t.updated_at,
		       COALESCE(ru.handle || '/' || r.name, ''),
		       (SELECT COUNT(*) FROM task_attempts x WHERE x.task_id = t.id),
		       COALESCE(pa.pr_state, ''), COALESCE(pa.pr_number, 0), COALESCE(pa.pr_url, ''),
		       COALESCE(pa.pr_branch, ''), COALESCE(pa.pr_error, '')
		FROM tasks t
		JOIN projects p ON p.id = t.project_id
		JOIN owners po ON po.id = p.owner_id
		JOIN owners u ON u.id = t.created_by
		LEFT JOIN task_attempts a ON a.id = t.current_attempt_id
		LEFT JOIN runners r ON r.id = a.runner_id
		LEFT JOIN owners ru ON ru.id = r.user_id
		LEFT JOIN task_attempts pa ON pa.id = ` + latestSuccess("t.id")
}

// latestSuccess is the id of a task's latest successful attempt, given an
// expression for the task's id. The task shows that attempt's pull request,
// so a retried task keeps its old one until a new attempt succeeds.
func latestSuccess(taskID string) string {
	return `(SELECT x.id FROM task_attempts x WHERE x.task_id = ` + taskID + ` AND x.outcome = 'succeeded' ORDER BY x.number DESC LIMIT 1)`
}

type scanner interface{ Scan(dest ...any) error }

func scanTask(row scanner, t *api.Task) (id int64, err error) {
	var tags string
	var created, updated int64
	var pr api.PullRequest
	if err := row.Scan(&id, &t.Project, &t.Number, &t.Title, &t.Spec, &tags, &t.Priority, &t.Status,
		&t.CreatedBy, &created, &updated, &t.Runner, &t.Attempts,
		&pr.State, &pr.Number, &pr.URL, &pr.Branch, &pr.Error); err != nil {
		return 0, err
	}
	if err := json.Unmarshal([]byte(tags), &t.Tags); err != nil {
		return 0, fmt.Errorf("task %d: bad tags %q: %w", id, tags, err)
	}
	t.CreatedAt, t.UpdatedAt = msTime(created), msTime(updated)
	if pr.State != "" {
		t.PR = &pr
	}
	return id, nil
}

// taskByID loads one task, spec included.
func (s *Store) taskByID(ctx context.Context, id int64) (api.Task, error) {
	var t api.Task
	_, err := scanTask(s.db.QueryRowContext(ctx, taskQuery(true)+` WHERE t.id = ?`, id), &t)
	return t, err
}

func normalizeTask(req api.CreateTaskRequest) (api.CreateTaskRequest, error) {
	req.Title = strings.TrimSpace(req.Title)
	switch {
	case req.Title == "":
		return req, errorf(ErrInvalid, "title is required")
	case utf8.RuneCountInString(req.Title) > maxTitleLen:
		return req, errorf(ErrInvalid, "title is longer than %d characters", maxTitleLen)
	case len(req.Spec) > maxSpecLen:
		return req, errorf(ErrInvalid, "spec is larger than %d KB", maxSpecLen>>10)
	}
	tags, err := normalizeTags(req.Tags, "task")
	if err != nil {
		return req, err
	}
	req.Tags = tags
	if req.Priority == "" {
		req.Priority = api.PriorityNormal
	}
	if !slices.Contains(api.Priorities, req.Priority) {
		return req, errorf(ErrInvalid, "unknown priority %q (want one of %s)", req.Priority, strings.Join(api.Priorities, ", "))
	}
	return req, nil
}

// normalizeTags lowercases, trims and dedupes the tags of a task or runner
// (what), and checks each one. The result is never nil.
func normalizeTags(in []string, what string) ([]string, error) {
	tags := []string{}
	for _, tag := range in {
		tag = strings.ToLower(strings.TrimSpace(tag))
		if tag == "" || slices.Contains(tags, tag) {
			continue
		}
		if err := naming.ValidateTag(tag); err != nil {
			return nil, errorf(ErrInvalid, "%v", err)
		}
		tags = append(tags, tag)
	}
	if len(tags) > maxTags {
		return nil, errorf(ErrInvalid, "a %s can have at most %d tags", what, maxTags)
	}
	return tags, nil
}

func validateRepoURL(u string) error {
	if u == "" {
		return nil
	}
	if len(u) > maxRepoURLLen {
		return errorf(ErrInvalid, "repo URL is longer than %d characters", maxRepoURLLen)
	}
	for _, prefix := range []string{"https://", "http://", "ssh://", "git@"} {
		if strings.HasPrefix(u, prefix) {
			return nil
		}
	}
	return errorf(ErrInvalid, "repo URL %q should start with https://, ssh:// or git@", u)
}

// eventRefs says what an event touched. subject is the person it was about
// (say, the member removed), and detail is JSON describing what changed.
type eventRefs struct {
	owner, project, task, runner, subject int64
	detail                                string
}

// event records that actorID did something. actorID 0 means jove itself
// (for example, expiring a lease).
func (s *Store) event(ctx context.Context, tx *sql.Tx, actorID int64, kind string, ref eventRefs) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO events (at, actor_id, kind, owner_id, project_id, task_id, runner_id, subject_id, detail) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.now().UnixMilli(), nullID(actorID), kind, nullID(ref.owner), nullID(ref.project), nullID(ref.task), nullID(ref.runner),
		nullID(ref.subject), ref.detail)
	return err
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

func isUnique(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && se.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}

func msTime(ms int64) time.Time { return time.UnixMilli(ms).UTC() }
