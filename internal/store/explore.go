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
		       g.max_queued_per_requester,
		       (SELECT COUNT(*) FROM memberships x WHERE x.group_id = o.id),
		       (SELECT COUNT(*) FROM projects p WHERE p.owner_id = o.id)
		FROM groups g JOIN owners o ON o.id = g.owner_id
		LEFT JOIN owners po ON po.id = g.primary_owner_id
		WHERE g.owner_id = ?`, id).
		Scan(&g.Handle, &g.DisplayName, &g.Visibility, &g.JoinPolicy, &g.PrimaryOwner, &created, &g.Description,
			&g.MaxQueuedPerRequester, &g.Members, &g.Projects)
	if errors.Is(err, sql.ErrNoRows) {
		return api.Group{}, errorf(ErrNotFound, "%q is a person, not a group", handle)
	}
	if err != nil {
		return api.Group{}, err
	}
	g.Role = role
	g.CreatedAt = msTime(created)
	people, err := s.groupPeople(ctx, []int64{id}, facepile)
	if err != nil {
		return api.Group{}, err
	}
	g.People = orEmpty(people[id])
	if role != api.RoleViewer { // members see where the repos live
		in, err := s.installationFor(ctx, `SELECT github_installation_id FROM groups WHERE owner_id = ?`, id)
		if err != nil {
			return api.Group{}, err
		}
		if in != nil {
			acc := in.API()
			g.GitHub = &acc
		}
	}
	return g, nil
}

// UpdateGroup changes a group's name, description, visibility or queue limit.
// Owners only.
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
		if n := req.MaxQueuedPerRequester; n != nil {
			if *n < 0 || *n > maxQueuedPerRequester {
				return errorf(ErrInvalid, "queued tasks per person must be 0 (no limit) to %d", maxQueuedPerRequester)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE groups SET max_queued_per_requester = ? WHERE owner_id = ?`, *n, id); err != nil {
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
		if err := s.detachRunners(ctx, tx, id, actor.ID, actor.ID, "the runner's owner left the group"); err != nil {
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
		SELECT o.id, o.handle, o.display_name, g.description, o.created_at,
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
	args := []any{now.Add(-7 * day).UnixMilli(), now.Add(-s.onlineWindow).UnixMilli(), actor.ID}
	if q := likePattern(query); q != "" {
		sqlQuery += ` AND (o.handle LIKE ? ESCAPE '\' OR o.display_name LIKE ? ESCAPE '\' OR g.description LIKE ? ESCAPE '\')`
		args = append(args, q, q, q)
	}
	rows, err := s.db.QueryContext(ctx, sqlQuery+` ORDER BY 9 DESC, 6 DESC, o.handle LIMIT 100`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cards := []api.GroupCard{}
	var ids []int64
	for rows.Next() {
		var c api.GroupCard
		var id, created int64
		if err := rows.Scan(&id, &c.Handle, &c.DisplayName, &c.Description, &created, &c.Members, &c.Projects,
			&c.OpenTasks, &c.Completed7d, &c.RunnersOnline, &c.Role); err != nil {
			return nil, err
		}
		c.CreatedAt = msTime(created)
		cards = append(cards, c)
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	people, err := s.groupPeople(ctx, ids, facepile)
	for i := range cards {
		cards[i].People = orEmpty(people[ids[i]])
	}
	return cards, err
}

// facepile is how many members a group's card shows.
const facepile = 5

// roleRank orders members owners first.
const roleRank = `CASE m.role WHEN 'owner' THEN 0 WHEN 'maintainer' THEN 1 WHEN 'member' THEN 2 WHEN 'contributor' THEN 3 ELSE 4 END`

// groupPeople returns the first limit members of each group, owners first.
func (s *Store) groupPeople(ctx context.Context, groupIDs []int64, limit int) (map[int64][]api.Member, error) {
	out := map[int64][]api.Member{}
	if len(groupIDs) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(groupIDs)+1)
	for _, id := range groupIDs {
		args = append(args, id)
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `
		SELECT group_id, handle, display_name, avatar_url, role, created_at FROM (
			SELECT m.group_id, o.handle, o.display_name, u.avatar_url, m.role, m.created_at,
			       ROW_NUMBER() OVER (PARTITION BY m.group_id ORDER BY `+roleRank+`, m.created_at, o.handle) AS n
			FROM memberships m JOIN owners o ON o.id = m.user_id JOIN users u ON u.owner_id = m.user_id
			WHERE m.group_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(groupIDs)), ",")+`)
		) WHERE n <= ? ORDER BY group_id, n`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var gid, joined int64
		var m api.Member
		if err := rows.Scan(&gid, &m.Handle, &m.DisplayName, &m.AvatarURL, &m.Role, &joined); err != nil {
			return nil, err
		}
		m.JoinedAt = msTime(joined)
		out[gid] = append(out[gid], m)
	}
	return out, rows.Err()
}

// GroupMembers lists everyone in a group, owners first, with the tasks their
// runners finished for it. Anyone who can see the group can see who's in it.
func (s *Store) GroupMembers(ctx context.Context, actor User, group string) ([]api.Member, error) {
	id, _, err := groupRole(ctx, s.db, actor, group)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT o.handle, o.display_name, u.avatar_url, m.role, m.created_at,
		       (SELECT COUNT(*) FROM task_attempts a
		         JOIN runners r ON r.id = a.runner_id
		         JOIN tasks t ON t.id = a.task_id
		         JOIN projects p ON p.id = t.project_id
		         WHERE r.user_id = m.user_id AND p.owner_id = m.group_id AND a.outcome = 'succeeded')
		FROM memberships m JOIN owners o ON o.id = m.user_id JOIN users u ON u.owner_id = m.user_id
		WHERE m.group_id = ?
		ORDER BY `+roleRank+`, m.created_at, o.handle`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	members := []api.Member{}
	for rows.Next() {
		var m api.Member
		var joined int64
		if err := rows.Scan(&m.Handle, &m.DisplayName, &m.AvatarURL, &m.Role, &joined, &m.Completed); err != nil {
			return nil, err
		}
		m.JoinedAt = msTime(joined)
		members = append(members, m)
	}
	return members, rows.Err()
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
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

// Person returns someone's profile, with the work the actor can see. It's
// visible to themselves, to anyone if they're in a public group, and to
// people who share a group with them.
func (s *Store) Person(ctx context.Context, actor User, handle string) (api.Person, error) {
	people, err := s.queryPeople(ctx, personColumns+` WHERE o.handle = ? AND (`+inPublicGroup+` OR o.id = ? OR `+sharesGroup+`)`,
		handle, actor.ID, actor.ID)
	if err != nil {
		return api.Person{}, err
	}
	if len(people) == 0 {
		return api.Person{}, errorf(ErrNotFound, "no public profile for %q", handle)
	}
	p := people[0]
	if p.Profile, err = s.profile(ctx, actor, p.Handle); err != nil {
		return api.Person{}, err
	}
	return p, nil
}

// sharesGroup holds when the person (o) and the actor (?) are in a group
// together.
const sharesGroup = `EXISTS (SELECT 1 FROM memberships sa JOIN memberships sb ON sb.group_id = sa.group_id
	WHERE sa.user_id = o.id AND sb.user_id = ?)`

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

