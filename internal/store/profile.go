package store

import (
	"context"
	"database/sql"

	"jove.run/jove/internal/api"
)

// visibleProject holds for a project (p, with its group g, if any) whose work
// the viewer (bound twice) may see: one in a public group, in a group the
// viewer belongs to, or the viewer's own.
const visibleProject = `(p.owner_id = ? OR g.visibility = 'public'
	OR EXISTS (SELECT 1 FROM memberships vm WHERE vm.group_id = p.owner_id AND vm.user_id = ?))`

// profileWork is every successful attempt by a person's runners (bound
// first) that the viewer may see.
const profileWork = `
	FROM task_attempts a
	JOIN runners r ON r.id = a.runner_id
	JOIN tasks t ON t.id = a.task_id
	JOIN projects p ON p.id = t.project_id
	JOIN owners po ON po.id = p.owner_id
	LEFT JOIN groups g ON g.owner_id = p.owner_id
	WHERE r.user_id = ? AND a.outcome = 'succeeded' AND ` + visibleProject

// profile gathers what someone's profile shows the viewer. Private groups
// and their work appear only to the group's members; projects under a
// person's own handle only to them.
func (s *Store) profile(ctx context.Context, viewer User, handle string) (*api.Profile, error) {
	var personID int64
	if err := s.db.QueryRowContext(ctx, `SELECT id FROM owners WHERE handle = ?`, handle).Scan(&personID); err != nil {
		return nil, err
	}
	work := []any{personID, viewer.ID, viewer.ID}
	pr := &api.Profile{Agents: []string{}, Groups: []api.ProfileGroup{}, Projects: []api.ProfileProject{}, Recent: []api.ProfileWork{}}

	var merged sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), SUM(a.pr_state = 'merged')`+profileWork, work...).Scan(&pr.Completed, &merged); err != nil {
		return nil, err
	}
	pr.PRsMerged = int(merged.Int64)

	if err := s.each(ctx, `SELECT DISTINCT r.agent`+profileWork+` ORDER BY 1`, work, func(rows *sql.Rows) error {
		var agent string
		err := rows.Scan(&agent)
		pr.Agents = append(pr.Agents, agent)
		return err
	}); err != nil {
		return nil, err
	}

	if err := s.each(ctx, `
		SELECT go.handle, go.display_name, g.visibility, m.role
		FROM memberships m
		JOIN groups g ON g.owner_id = m.group_id
		JOIN owners go ON go.id = m.group_id
		WHERE m.user_id = ? AND (g.visibility = 'public' OR m.user_id = ?
			OR EXISTS (SELECT 1 FROM memberships vm WHERE vm.group_id = m.group_id AND vm.user_id = ?))
		ORDER BY go.handle`, []any{personID, viewer.ID, viewer.ID}, func(rows *sql.Rows) error {
		var g api.ProfileGroup
		err := rows.Scan(&g.Handle, &g.DisplayName, &g.Visibility, &g.Role)
		pr.Groups = append(pr.Groups, g)
		return err
	}); err != nil {
		return nil, err
	}

	if err := s.each(ctx, `
		SELECT po.handle || '/' || p.name, COALESCE(g.visibility, 'personal'), COUNT(*), MAX(COALESCE(a.ended_at, a.started_at))`+
		profileWork+` GROUP BY p.id ORDER BY 4 DESC LIMIT 20`, work, func(rows *sql.Rows) error {
		var p api.ProfileProject
		var last int64
		err := rows.Scan(&p.Project, &p.Visibility, &p.Completed, &last)
		p.LastAt = msTime(last)
		pr.Projects = append(pr.Projects, p)
		return err
	}); err != nil {
		return nil, err
	}

	if err := s.each(ctx, `
		SELECT po.handle || '/' || p.name, t.number, t.title, COALESCE(g.visibility, 'personal'),
		       COALESCE(a.ended_at, a.started_at), a.pr_state, COALESCE(a.pr_number, 0), COALESCE(a.pr_url, ''), a.pr_branch`+
		profileWork+` ORDER BY 5 DESC, a.id DESC LIMIT 10`, work, func(rows *sql.Rows) error {
		var w api.ProfileWork
		var at int64
		var state, url, branch string
		var number int
		if err := rows.Scan(&w.Project, &w.Number, &w.Title, &w.Visibility, &at, &state, &number, &url, &branch); err != nil {
			return err
		}
		w.At = msTime(at)
		if state != "" {
			w.PR = &api.PullRequest{Number: number, URL: url, Branch: branch, State: state}
		}
		pr.Recent = append(pr.Recent, w)
		return nil
	}); err != nil {
		return nil, err
	}
	return pr, nil
}

// each runs query and calls fn for every row, closing the rows before it
// returns (the store has one connection).
func (s *Store) each(ctx context.Context, query string, args []any, fn func(*sql.Rows) error) error {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
