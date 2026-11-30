package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"

	"jove.run/jove/internal/api"
)

const maxDescriptionLen = 280

// GetGroup returns one group as the actor sees it: their role, or viewer for
// a public group they haven't joined.
func (s *Store) GetGroup(ctx context.Context, actor User, handle string) (api.Group, error) {
	id, role, err := roleIn(ctx, s.db, actor, handle)
	if err != nil {
		return api.Group{}, err
	}
	var g api.Group
	var created int64
	err = s.db.QueryRowContext(ctx, `
		SELECT o.handle, o.display_name, g.visibility, g.join_policy, COALESCE(po.handle, ''), o.created_at, g.description,
		       (SELECT COUNT(*) FROM memberships x WHERE x.group_id = o.id),
		       (SELECT COUNT(*) FROM projects p WHERE p.owner_id = o.id)
		FROM groups g JOIN owners o ON o.id = g.owner_id
		LEFT JOIN owners po ON po.id = g.primary_owner_id
		WHERE g.owner_id = ?`, id).
		Scan(&g.Handle, &g.DisplayName, &g.Visibility, &g.JoinPolicy, &g.PrimaryOwner, &created, &g.Description, &g.Members, &g.Projects)
	if errors.Is(err, sql.ErrNoRows) {
		return api.Group{}, errorf(ErrNotFound, "%q is a person, not a group", handle)
	}
	if err != nil {
		return api.Group{}, err
	}
	g.Role = role
	g.CreatedAt = msTime(created)
	return g, nil
}

// UpdateGroup changes a group's name, description or visibility. Owners only.
// Public groups are open to join; private ones are invite-only.
func (s *Store) UpdateGroup(ctx context.Context, actor User, handle string, req api.UpdateGroupRequest) (api.Group, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		id, role, err := roleIn(ctx, tx, actor, handle)
		if err != nil {
			return err
		}
		if role != api.RoleOwner {
			return errorf(ErrForbidden, "only owners of %s can change its settings", handle)
		}
		if req.DisplayName != nil {
			name := strings.TrimSpace(*req.DisplayName)
			if utf8.RuneCountInString(name) > maxDisplayNameLen {
				return errorf(ErrInvalid, "display name is longer than %d characters", maxDisplayNameLen)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE owners SET display_name = ? WHERE id = ?`, name, id); err != nil {
				return err
			}
		}
		if req.Description != nil {
			desc := strings.TrimSpace(*req.Description)
			if utf8.RuneCountInString(desc) > maxDescriptionLen {
				return errorf(ErrInvalid, "description is longer than %d characters", maxDescriptionLen)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE groups SET description = ? WHERE owner_id = ?`, desc, id); err != nil {
				return err
			}
		}
		if req.Visibility != nil {
			policy := map[string]string{"public": "open", "private": "invite"}[*req.Visibility]
			if policy == "" {
				return errorf(ErrInvalid, "visibility must be public or private")
			}
			if _, err := tx.ExecContext(ctx, `UPDATE groups SET visibility = ?, join_policy = ? WHERE owner_id = ?`, *req.Visibility, policy, id); err != nil {
				return err
			}
			return s.event(ctx, tx, actor.ID, "group.made_"+*req.Visibility, eventRefs{owner: id})
		}
		return nil
	})
	if err != nil {
		return api.Group{}, err
	}
	return s.GetGroup(ctx, actor, handle)
}

// JoinGroup adds the actor to a public group as a contributor: they can run
// its tasks, and maintainers can promote them.
func (s *Store) JoinGroup(ctx context.Context, actor User, handle string) (api.Group, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		id, role, err := roleIn(ctx, tx, actor, handle)
		if err != nil {
			return err
		}
		if role != api.RoleViewer {
			return nil // already a member
		}
		var policy string
		if err := tx.QueryRowContext(ctx, `SELECT join_policy FROM groups WHERE owner_id = ?`, id).Scan(&policy); err != nil {
			return err
		}
		if policy != "open" {
			return errorf(ErrForbidden, "%s isn't open to join", handle)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO memberships (group_id, user_id, role, created_at) VALUES (?, ?, ?, ?)`,
			id, actor.ID, api.RoleContributor, s.now().UnixMilli()); err != nil {
			return err
		}
		return s.event(ctx, tx, actor.ID, "group.joined", eventRefs{owner: id})
	})
	if err != nil {
		return api.Group{}, err
	}
	return s.GetGroup(ctx, actor, handle)
}

// LeaveGroup removes the actor from a group. The primary owner can't leave
// until they hand the group on.
func (s *Store) LeaveGroup(ctx context.Context, actor User, handle string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		id, role, err := roleIn(ctx, tx, actor, handle)
		if err != nil {
			return err
		}
		if role == api.RoleViewer {
			return errorf(ErrConflict, "you aren't a member of %s", handle)
		}
		var primary sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT primary_owner_id FROM groups WHERE owner_id = ?`, id).Scan(&primary); err != nil {
			return err
		}
		if primary.Int64 == actor.ID {
			return errorf(ErrConflict, "you're the primary owner of %s; hand it on before leaving", handle)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM memberships WHERE group_id = ? AND user_id = ?`, id, actor.ID); err != nil {
			return err
		}
		return s.event(ctx, tx, actor.ID, "group.left", eventRefs{owner: id})
	})
}

// ExploreGroups lists public groups, busiest first, optionally filtered by
// a search term.
func (s *Store) ExploreGroups(ctx context.Context, actor User, query string) ([]api.GroupCard, error) {
	now := s.now()
	sqlQuery := `
		SELECT o.handle, o.display_name, g.description, o.created_at,
		       (SELECT COUNT(*) FROM memberships m WHERE m.group_id = o.id),
		       (SELECT COUNT(*) FROM projects p WHERE p.owner_id = o.id),
		       (SELECT COUNT(*) FROM tasks t JOIN projects p ON p.id = t.project_id
		         WHERE p.owner_id = o.id AND t.status IN ('queued', 'running', 'review')),
		       (SELECT COUNT(*) FROM task_attempts a JOIN tasks t ON t.id = a.task_id JOIN projects p ON p.id = t.project_id
		         WHERE p.owner_id = o.id AND a.outcome = 'succeeded' AND a.ended_at >= ?),
		       (SELECT COUNT(DISTINCT r.id) FROM runners r
		         JOIN runner_projects rp ON rp.runner_id = r.id JOIN projects p ON p.id = rp.project_id
		         WHERE p.owner_id = o.id AND (r.polling_since IS NOT NULL OR r.last_seen_at >= ?)),
		       COALESCE((SELECT m.role FROM memberships m WHERE m.group_id = o.id AND m.user_id = ?), '')
		FROM groups g JOIN owners o ON o.id = g.owner_id
		WHERE g.visibility = 'public'`
	args := []any{now.Add(-30 * day).UnixMilli(), now.Add(-s.onlineWindow).UnixMilli(), actor.ID}
	if q := likePattern(query); q != "" {
		sqlQuery += ` AND (o.handle LIKE ? ESCAPE '\' OR o.display_name LIKE ? ESCAPE '\' OR g.description LIKE ? ESCAPE '\')`
		args = append(args, q, q, q)
	}
	rows, err := s.db.QueryContext(ctx, sqlQuery+` ORDER BY 8 DESC, 5 DESC, o.handle LIMIT 100`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cards := []api.GroupCard{}
	for rows.Next() {
		var c api.GroupCard
		var created int64
		if err := rows.Scan(&c.Handle, &c.DisplayName, &c.Description, &created, &c.Members, &c.Projects,
			&c.OpenTasks, &c.Completed30d, &c.RunnersOnline, &c.Role); err != nil {
			return nil, err
		}
		c.CreatedAt = msTime(created)
		cards = append(cards, c)
	}
	return cards, rows.Err()
}

// personColumns selects a person and the tasks their runners finished in
// public groups.
const personColumns = `
	SELECT o.id, o.handle, o.display_name, us.avatar_url, us.github_login, o.created_at,
	       (SELECT COUNT(*) FROM task_attempts a
	         JOIN runners r ON r.id = a.runner_id
	         JOIN tasks t ON t.id = a.task_id
	         JOIN projects p ON p.id = t.project_id
	         JOIN groups g ON g.owner_id = p.owner_id
	         WHERE r.user_id = o.id AND a.outcome = 'succeeded' AND g.visibility = 'public')
	FROM users us JOIN owners o ON o.id = us.owner_id`

// inPublicGroup holds for people in at least one public group.
const inPublicGroup = `EXISTS (SELECT 1 FROM memberships m JOIN groups g ON g.owner_id = m.group_id
	WHERE m.user_id = o.id AND g.visibility = 'public')`

// ExplorePeople lists public contributors: people in at least one public
// group. People only in private groups are never listed.
func (s *Store) ExplorePeople(ctx context.Context, query string) ([]api.Person, error) {
	sqlQuery := personColumns + ` WHERE ` + inPublicGroup
	var args []any
	if q := likePattern(query); q != "" {
		sqlQuery += ` AND (o.handle LIKE ? ESCAPE '\' OR o.display_name LIKE ? ESCAPE '\' OR us.github_login LIKE ? ESCAPE '\')`
		args = append(args, q, q, q)
	}
	return s.queryPeople(ctx, sqlQuery+` ORDER BY 7 DESC, o.handle LIMIT 100`, args...)
}

// Person returns someone's profile. People who aren't in any public group
// are visible only to themselves.
func (s *Store) Person(ctx context.Context, actor User, handle string) (api.Person, error) {
	people, err := s.queryPeople(ctx, personColumns+` WHERE o.handle = ? AND (`+inPublicGroup+` OR o.id = ?)`, handle, actor.ID)
	if err != nil {
		return api.Person{}, err
	}
	if len(people) == 0 {
		return api.Person{}, errorf(ErrNotFound, "no public profile for %q", handle)
	}
	return people[0], nil
}

func (s *Store) queryPeople(ctx context.Context, query string, args ...any) ([]api.Person, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	people := []api.Person{}
	var ids []int64
	for rows.Next() {
		var p api.Person
		var id, created int64
		if err := rows.Scan(&id, &p.Handle, &p.DisplayName, &p.AvatarURL, &p.GitHubLogin, &created, &p.Completed); err != nil {
			rows.Close()
			return nil, err
		}
		p.CreatedAt = msTime(created)
		people = append(people, p)
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, id := range ids {
		groups, err := s.publicGroupsOf(ctx, id)
		if err != nil {
			return nil, err
		}
		people[i].Groups = groups
	}
	return people, nil
}

func (s *Store) publicGroupsOf(ctx context.Context, userID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT go.handle FROM memberships m
		JOIN groups g ON g.owner_id = m.group_id
		JOIN owners go ON go.id = m.group_id
		WHERE m.user_id = ? AND g.visibility = 'public'
		ORDER BY go.handle`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []string{}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		groups = append(groups, h)
	}
	return groups, rows.Err()
}

// likePattern turns a search term into a LIKE pattern, escaping wildcards.
func likePattern(q string) string {
	q = strings.TrimSpace(q)
	if q == "" {
		return ""
	}
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

