package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"jove.run/jove/internal/api"
)

// Members: invite links, roles, removing people and handing a group on.
//
// Who may do what:
//   - Owners invite with any role but owner, change anyone's role, and
//     remove anyone but the primary owner.
//   - Maintainers invite members, contributors and requesters, and move
//     people among those roles or remove them.
//   - The primary owner stays an owner until they hand the group on to
//     another owner, and a group always keeps at least one owner.

const (
	invitePrefix     = "ji_"
	defaultInviteTTL = 7 * day
	maxInviteTTL     = 30 * day
	maxInviteUses    = 10000
)

// roles are the membership roles, most privileged first.
var roles = []string{api.RoleOwner, api.RoleMaintainer, api.RoleMember, api.RoleContributor, api.RoleRequester}

// rank orders roles: 0 for owner, then down the list. Anything else ranks last.
func rank(role string) int {
	for i, r := range roles {
		if r == role {
			return i
		}
	}
	return len(roles)
}

// mayInvite reports whether someone with role may hand out invites that make
// people invited. Nobody invites owners: promote people once they've joined.
func mayInvite(role, invited string) bool {
	switch invited {
	case api.RoleMaintainer:
		return role == api.RoleOwner
	case api.RoleMember, api.RoleContributor, api.RoleRequester:
		return canManageProjects(role)
	}
	return false
}

// mayManage reports whether someone with role may act on a member holding
// target: change their role (checked for both the old and the new role) or
// remove them. Owners manage everyone; maintainers only members,
// contributors and requesters.
func mayManage(role, target string) bool {
	switch role {
	case api.RoleOwner:
		return rank(target) < len(roles)
	case api.RoleMaintainer:
		return target == api.RoleMember || target == api.RoleContributor || target == api.RoleRequester
	}
	return false
}

// inGroup is roleIn for groups: it resolves the group and the actor's role
// in it.
func inGroup(ctx context.Context, q querier, actor User, group string) (int64, string, error) {
	id, role, err := roleIn(ctx, q, actor, group)
	if err != nil {
		return 0, "", err
	}
	var isGroup int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM groups WHERE owner_id = ?`, id).Scan(&isGroup); err != nil {
		return 0, "", err
	}
	if isGroup == 0 {
		return 0, "", errorf(ErrInvalid, "%s is a person, not a group", group)
	}
	return id, role, nil
}

// memberOf finds handle's membership in a group.
func memberOf(ctx context.Context, q querier, groupID int64, group, handle string) (userID int64, role string, err error) {
	err = q.QueryRowContext(ctx, `
		SELECT o.id, m.role FROM owners o
		JOIN memberships m ON m.user_id = o.id AND m.group_id = ?
		WHERE o.handle = ?`, groupID, handle).Scan(&userID, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", errorf(ErrNotFound, "%s isn't a member of %s", handle, group)
	}
	return userID, role, err
}

// keepOwner refuses to take ownership from userID when they're the primary
// owner or the group's last owner.
func keepOwner(ctx context.Context, tx *sql.Tx, groupID, userID int64, group, handle string) error {
	var primary sql.NullInt64
	var owners int
	if err := tx.QueryRowContext(ctx, `
		SELECT primary_owner_id, (SELECT COUNT(*) FROM memberships WHERE group_id = ? AND role = 'owner')
		FROM groups WHERE owner_id = ?`, groupID, groupID).Scan(&primary, &owners); err != nil {
		return err
	}
	if primary.Valid && primary.Int64 == userID {
		return errorf(ErrConflict, "%s is the primary owner of %s; they have to hand it on to another owner first", handle, group)
	}
	if owners <= 1 {
		return errorf(ErrConflict, "%s is the last owner of %s; make someone else an owner first", handle, group)
	}
	return nil
}

// detail encodes an event's detail as JSON from key, value pairs.
func detail(kv ...any) string {
	m := make(map[string]any, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// SetMemberRole changes a member's role. Owners may give anyone any role;
// maintainers may only move people among member, contributor and requester.
// Someone who can no longer run tasks stops serving the group's projects.
func (s *Store) SetMemberRole(ctx context.Context, actor User, group, handle, role string) (api.Member, error) {
	if rank(role) == len(roles) {
		return api.Member{}, errorf(ErrInvalid, "unknown role %q (want one of %s)", role, strings.Join(roles, ", "))
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		groupID, actorRole, err := inGroup(ctx, tx, actor, group)
		if err != nil {
			return err
		}
		if !canManageProjects(actorRole) {
			return errorf(ErrForbidden, "only owners and maintainers of %s can change roles", group)
		}
		userID, current, err := memberOf(ctx, tx, groupID, group, handle)
		if err != nil {
			return err
		}
		if !mayManage(actorRole, current) || !mayManage(actorRole, role) {
			return errorf(ErrForbidden, "maintainers can only move people among member, contributor and requester; ask an owner of %s", group)
		}
		if current == role {
			return nil
		}
		if current == api.RoleOwner {
			if err := keepOwner(ctx, tx, groupID, userID, group, handle); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE memberships SET role = ? WHERE group_id = ? AND user_id = ?`, role, groupID, userID); err != nil {
			return err
		}
		if !canRunTasks(role) {
			if err := s.detachRunners(ctx, tx, groupID, userID, actor.ID, "the runner's owner can no longer run this group's tasks"); err != nil {
				return err
			}
		}
		return s.event(ctx, tx, actor.ID, "member.role_changed",
			eventRefs{owner: groupID, subject: userID, detail: detail("from", current, "to", role)})
	})
	if err != nil {
		return api.Member{}, err
	}
	return s.groupMember(ctx, group, handle)
}

// RemoveMember takes someone out of a group. Owners may remove anyone but the
// primary owner; maintainers may remove members, contributors and requesters.
// The person's runners stop serving the group's projects at once, and tasks
// they were running there go back to the queue.
func (s *Store) RemoveMember(ctx context.Context, actor User, group, handle string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		groupID, actorRole, err := inGroup(ctx, tx, actor, group)
		if err != nil {
			return err
		}
		if !canManageProjects(actorRole) {
			return errorf(ErrForbidden, "only owners and maintainers of %s can remove people", group)
		}
		userID, current, err := memberOf(ctx, tx, groupID, group, handle)
		if err != nil {
			return err
		}
		if !mayManage(actorRole, current) {
			return errorf(ErrForbidden, "maintainers can only remove members, contributors and requesters; ask an owner of %s", group)
		}
		if current == api.RoleOwner {
			if err := keepOwner(ctx, tx, groupID, userID, group, handle); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM memberships WHERE group_id = ? AND user_id = ?`, groupID, userID); err != nil {
			return err
		}
		if err := s.detachRunners(ctx, tx, groupID, userID, actor.ID, "the runner's owner was removed from the group"); err != nil {
			return err
		}
		return s.event(ctx, tx, actor.ID, "member.removed", eventRefs{owner: groupID, subject: userID, detail: detail("role", current)})
	})
}

// TransferPrimaryOwner hands a group on to another of its owners. Only the
// primary owner can; they stay an owner.
func (s *Store) TransferPrimaryOwner(ctx context.Context, actor User, group, handle string) (api.Group, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		groupID, _, err := inGroup(ctx, tx, actor, group)
		if err != nil {
			return err
		}
		var primary sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT primary_owner_id FROM groups WHERE owner_id = ?`, groupID).Scan(&primary); err != nil {
			return err
		}
		if primary.Int64 != actor.ID {
			return errorf(ErrForbidden, "only the primary owner of %s can hand it on", group)
		}
		userID, role, err := memberOf(ctx, tx, groupID, group, handle)
		if err != nil {
			return err
		}
		if role != api.RoleOwner {
			return errorf(ErrConflict, "%s is a %s of %s; make them an owner first", handle, role, group)
		}
		if userID == actor.ID {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE groups SET primary_owner_id = ? WHERE owner_id = ?`, userID, groupID); err != nil {
			return err
		}
		return s.event(ctx, tx, actor.ID, "group.primary_owner_changed",
			eventRefs{owner: groupID, subject: userID, detail: detail("from", actor.Handle, "to", handle)})
	})
	if err != nil {
		return api.Group{}, err
	}
	return s.GetGroup(ctx, actor, group)
}

// detachRunners stops a person's runners serving a group's projects and puts
// whatever they were running there back in the queue; on its next heartbeat
// the runner learns it lost the task. ClaimTask checks membership too, so
// this keeps the pooled capacity shown on boards honest and cuts off work
// already in progress.
func (s *Store) detachRunners(ctx context.Context, tx *sql.Tx, groupID, userID, actorID int64, reason string) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT a.id, a.task_id, t.project_id, a.runner_id
		FROM task_attempts a
		JOIN tasks t ON t.id = a.task_id
		JOIN projects p ON p.id = t.project_id
		JOIN runners r ON r.id = a.runner_id
		WHERE r.user_id = ? AND p.owner_id = ? AND a.outcome = 'running'`, userID, groupID)
	if err != nil {
		return err
	}
	type held struct {
		attemptRow
		runnerID int64
	}
	var all []held
	for rows.Next() {
		var h held
		if err := rows.Scan(&h.id, &h.taskID, &h.projectID, &h.runnerID); err != nil {
			rows.Close()
			return err
		}
		all = append(all, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, h := range all {
		if err := s.endAttempt(ctx, tx, h.attemptRow, api.OutcomeReleased, api.StatusQueued, attemptResult{err: reason}); err != nil {
			return err
		}
		if err := s.event(ctx, tx, actorID, "task.released", eventRefs{project: h.projectID, task: h.taskID, runner: h.runnerID}); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `
		DELETE FROM runner_projects
		WHERE runner_id IN (SELECT id FROM runners WHERE user_id = ?)
		  AND project_id IN (SELECT id FROM projects WHERE owner_id = ?)`, userID, groupID)
	return err
}

// groupMember returns one member as the members list shows them.
func (s *Store) groupMember(ctx context.Context, group, handle string) (api.Member, error) {
	var m api.Member
	var joined int64
	err := s.db.QueryRowContext(ctx, `
		SELECT o.handle, o.display_name, u.avatar_url, m.role, m.created_at
		FROM memberships m
		JOIN owners o ON o.id = m.user_id
		JOIN users u ON u.owner_id = m.user_id
		JOIN owners g ON g.id = m.group_id
		WHERE g.handle = ? AND o.handle = ?`, group, handle).Scan(&m.Handle, &m.DisplayName, &m.AvatarURL, &m.Role, &joined)
	if errors.Is(err, sql.ErrNoRows) {
		return api.Member{}, errorf(ErrNotFound, "%s isn't a member of %s", handle, group)
	}
	m.JoinedAt = msTime(joined)
	return m, err
}

// CreateInvite makes a link that lets people join a group with a role.
// Owners invite maintainers, members, contributors and requesters;
// maintainers all of those but maintainers. The returned invite carries the
// code, which is never shown again.
func (s *Store) CreateInvite(ctx context.Context, actor User, group string, req api.CreateInviteRequest) (api.Invite, error) {
	role := req.Role
	if role == "" {
		role = api.RoleMember
	}
	switch role {
	case api.RoleMaintainer, api.RoleMember, api.RoleContributor, api.RoleRequester:
	case api.RoleOwner:
		return api.Invite{}, errorf(ErrInvalid, "invites can't make owners; make someone an owner once they've joined")
	default:
		return api.Invite{}, errorf(ErrInvalid, "unknown role %q (want maintainer, member, contributor or requester)", role)
	}
	if req.ExpiresIn < 0 || req.ExpiresIn > int64(maxInviteTTL/time.Second) {
		return api.Invite{}, errorf(ErrInvalid, "an invite can last at most %d days", maxInviteTTL/day)
	}
	ttl := defaultInviteTTL
	if req.ExpiresIn != 0 {
		ttl = time.Duration(req.ExpiresIn) * time.Second
	}
	if req.MaxUses < 0 || req.MaxUses > maxInviteUses {
		return api.Invite{}, errorf(ErrInvalid, "max uses must be between 1 and %d, or 0 for no limit", maxInviteUses)
	}
	code, err := randomToken(invitePrefix)
	if err != nil {
		return api.Invite{}, err
	}
	var id int64
	err = s.tx(ctx, func(tx *sql.Tx) error {
		groupID, actorRole, err := inGroup(ctx, tx, actor, group)
		if err != nil {
			return err
		}
		if !mayInvite(actorRole, role) {
			if canManageProjects(actorRole) {
				return errorf(ErrForbidden, "only owners of %s can invite maintainers", group)
			}
			return errorf(ErrForbidden, "only owners and maintainers of %s can invite people", group)
		}
		now := s.now()
		var maxUses any
		if req.MaxUses > 0 {
			maxUses = req.MaxUses
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO invites (group_id, code_hash, role, created_by, created_at, expires_at, max_uses)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			groupID, hashToken(code), role, actor.ID, now.UnixMilli(), now.Add(ttl).UnixMilli(), maxUses)
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		return s.event(ctx, tx, actor.ID, "invite.created", eventRefs{owner: groupID, detail: detail("invite", id, "role", role)})
	})
	if err != nil {
		return api.Invite{}, err
	}
	invites, err := s.queryInvites(ctx, `i.id = ?`, id)
	if err != nil {
		return api.Invite{}, err
	}
	inv := invites[0]
	inv.Code = code
	return inv, nil
}

// ListInvites returns a group's invites that can still be accepted, newest
// first. Owners and maintainers only.
func (s *Store) ListInvites(ctx context.Context, actor User, group string) ([]api.Invite, error) {
	groupID, role, err := inGroup(ctx, s.db, actor, group)
	if err != nil {
		return nil, err
	}
	if !canManageProjects(role) {
		return nil, errorf(ErrForbidden, "only owners and maintainers of %s can see its invites", group)
	}
	return s.queryInvites(ctx, `i.group_id = ? AND `+inviteUsable, groupID, s.now().UnixMilli())
}

// RevokeInvite stops an invite working. Owners and maintainers only.
func (s *Store) RevokeInvite(ctx context.Context, actor User, group string, id int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		groupID, role, err := inGroup(ctx, tx, actor, group)
		if err != nil {
			return err
		}
		if !canManageProjects(role) {
			return errorf(ErrForbidden, "only owners and maintainers of %s can revoke invites", group)
		}
		res, err := tx.ExecContext(ctx,
			`UPDATE invites SET revoked_at = ? WHERE id = ? AND group_id = ? AND revoked_at IS NULL`, s.now().UnixMilli(), id, groupID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			if err == nil {
				err = errorf(ErrNotFound, "%s has no invite %d, or it was already revoked", group, id)
			}
			return err
		}
		return s.event(ctx, tx, actor.ID, "invite.revoked", eventRefs{owner: groupID, detail: detail("invite", id)})
	})
}

// inviteUsable holds for invites that can still be accepted: not revoked,
// not expired (the parameter is now), not used up, and made by someone who
// may still hand out that role. Removing or demoting whoever made an invite
// stops it working.
const inviteUsable = `i.revoked_at IS NULL AND i.expires_at > ? AND (i.max_uses IS NULL OR i.uses < i.max_uses)
	AND EXISTS (SELECT 1 FROM memberships cm WHERE cm.group_id = i.group_id AND cm.user_id = i.created_by
	            AND (cm.role = 'owner' OR (cm.role = 'maintainer' AND i.role <> 'maintainer')))`

func (s *Store) queryInvites(ctx context.Context, filter string, args ...any) ([]api.Invite, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT i.id, g.handle, i.role, c.handle, i.created_at, i.expires_at, COALESCE(i.max_uses, 0), i.uses
		FROM invites i
		JOIN owners g ON g.id = i.group_id
		JOIN owners c ON c.id = i.created_by
		WHERE `+filter+`
		ORDER BY i.created_at DESC, i.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	invites := []api.Invite{}
	for rows.Next() {
		var inv api.Invite
		var created, expires int64
		if err := rows.Scan(&inv.ID, &inv.Group, &inv.Role, &inv.CreatedBy, &created, &expires, &inv.MaxUses, &inv.Uses); err != nil {
			return nil, err
		}
		inv.CreatedAt, inv.ExpiresAt = msTime(created), msTime(expires)
		invites = append(invites, inv)
	}
	return invites, rows.Err()
}

// inviteRow is an invite looked up by its code.
type inviteRow struct {
	id, groupID, createdBy int64
	group, role            string
	expires                int64
	maxUses                sql.NullInt64
	uses                   int64
	revoked                bool
	creatorRole            string // "" if they've left the group
}

func findInvite(ctx context.Context, q querier, code string) (inviteRow, error) {
	invalid := errorf(ErrNotFound, "this invite link isn't valid; check you copied all of it")
	if !strings.HasPrefix(code, invitePrefix) {
		return inviteRow{}, invalid
	}
	var r inviteRow
	err := q.QueryRowContext(ctx, `
		SELECT i.id, i.group_id, i.created_by, g.handle, i.role, i.expires_at, i.max_uses, i.uses, i.revoked_at IS NOT NULL,
		       COALESCE(cm.role, '')
		FROM invites i
		JOIN owners g ON g.id = i.group_id
		LEFT JOIN memberships cm ON cm.group_id = i.group_id AND cm.user_id = i.created_by
		WHERE i.code_hash = ?`, hashToken(code)).
		Scan(&r.id, &r.groupID, &r.createdBy, &r.group, &r.role, &r.expires, &r.maxUses, &r.uses, &r.revoked, &r.creatorRole)
	if errors.Is(err, sql.ErrNoRows) {
		return inviteRow{}, invalid
	}
	return r, err
}

// usable explains why an invite can't be accepted, mirroring inviteUsable.
func (r inviteRow) usable(now time.Time) error {
	switch {
	case r.revoked:
		return errorf(ErrNotFound, "this invite to %s was revoked; ask for a new one", r.group)
	case r.expires <= now.UnixMilli():
		return errorf(ErrNotFound, "this invite to %s expired on %s; ask for a new one", r.group, msTime(r.expires).Format("Jan 2"))
	case r.maxUses.Valid && r.uses >= r.maxUses.Int64:
		return errorf(ErrNotFound, "this invite to %s has been used up; ask for a new one", r.group)
	case !mayInvite(r.creatorRole, r.role):
		return errorf(ErrNotFound, "whoever made this invite to %s can no longer invite people; ask for a new one", r.group)
	}
	return nil
}

// InvitePreview shows what an invite link offers: the group, the role and
// who sent it. Anyone holding a working link may see it, signed in or not.
func (s *Store) InvitePreview(ctx context.Context, actor User, code string) (api.InvitePreview, error) {
	inv, err := findInvite(ctx, s.db, code)
	if err != nil {
		return api.InvitePreview{}, err
	}
	if err := inv.usable(s.now()); err != nil {
		return api.InvitePreview{}, err
	}
	p := api.InvitePreview{Group: inv.group, Role: inv.role, ExpiresAt: msTime(inv.expires)}
	if err := s.db.QueryRowContext(ctx, `
		SELECT o.display_name, g.description, g.visibility, (SELECT COUNT(*) FROM memberships x WHERE x.group_id = o.id)
		FROM groups g JOIN owners o ON o.id = g.owner_id WHERE g.owner_id = ?`, inv.groupID).
		Scan(&p.DisplayName, &p.Description, &p.Visibility, &p.Members); err != nil {
		return api.InvitePreview{}, err
	}
	var joined int64
	if err := s.db.QueryRowContext(ctx, `
		SELECT o.handle, o.display_name, u.avatar_url, ?, COALESCE(m.created_at, 0)
		FROM owners o JOIN users u ON u.owner_id = o.id
		LEFT JOIN memberships m ON m.user_id = o.id AND m.group_id = ?
		WHERE o.id = ?`, inv.creatorRole, inv.groupID, inv.createdBy).
		Scan(&p.InvitedBy.Handle, &p.InvitedBy.DisplayName, &p.InvitedBy.AvatarURL, &p.InvitedBy.Role, &joined); err != nil {
		return api.InvitePreview{}, err
	}
	p.InvitedBy.JoinedAt = msTime(joined)
	if actor.ID != 0 {
		err := s.db.QueryRowContext(ctx, `SELECT role FROM memberships WHERE group_id = ? AND user_id = ?`, inv.groupID, actor.ID).Scan(&p.CurrentRole)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return api.InvitePreview{}, err
		}
	}
	people, err := s.groupPeople(ctx, []int64{inv.groupID}, facepile)
	p.People = orEmpty(people[inv.groupID])
	return p, err
}

// AcceptInvite makes the actor a member of the invite's group with its role.
// Someone already in the group keeps whichever role is higher; only joining
// or a promotion uses up one of the invite's uses.
func (s *Store) AcceptInvite(ctx context.Context, actor User, code string) (api.Group, error) {
	if actor.ID == 0 {
		return api.Group{}, errorf(ErrUnauthorized, "sign in to accept an invite")
	}
	var group string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		inv, err := findInvite(ctx, tx, code)
		if err != nil {
			return err
		}
		if err := inv.usable(s.now()); err != nil {
			return err
		}
		group = inv.group
		var current string
		err = tx.QueryRowContext(ctx, `SELECT role FROM memberships WHERE group_id = ? AND user_id = ?`, inv.groupID, actor.ID).Scan(&current)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO memberships (group_id, user_id, role, created_at) VALUES (?, ?, ?, ?)`,
				inv.groupID, actor.ID, inv.role, s.now().UnixMilli()); err != nil {
				return err
			}
		case err != nil:
			return err
		case rank(inv.role) < rank(current):
			if _, err := tx.ExecContext(ctx,
				`UPDATE memberships SET role = ? WHERE group_id = ? AND user_id = ?`, inv.role, inv.groupID, actor.ID); err != nil {
				return err
			}
		default:
			return nil // already in with this role or a higher one
		}
		if _, err := tx.ExecContext(ctx, `UPDATE invites SET uses = uses + 1 WHERE id = ?`, inv.id); err != nil {
			return err
		}
		d := detail("invite", inv.id, "role", inv.role)
		if current != "" {
			d = detail("invite", inv.id, "from", current, "role", inv.role)
		}
		return s.event(ctx, tx, actor.ID, "invite.accepted", eventRefs{owner: inv.groupID, subject: actor.ID, detail: d})
	})
	if err != nil {
		return api.Group{}, err
	}
	return s.GetGroup(ctx, actor, group)
}
