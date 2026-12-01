package store

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"jove.run/jove/internal/api"
)

func invite(t *testing.T, s *Store, u User, role string, maxUses int) api.Invite {
	t.Helper()
	inv, err := s.CreateInvite(context.Background(), u, "weekend-hackers", api.CreateInviteRequest{Role: role, MaxUses: maxUses})
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

func roleOf(t *testing.T, s *Store, u User) string {
	t.Helper()
	var role string
	if err := s.db.QueryRow(`SELECT COALESCE((SELECT role FROM memberships m JOIN owners g ON g.id = m.group_id
		WHERE g.handle = 'weekend-hackers' AND m.user_id = ?), '')`, u.ID).Scan(&role); err != nil {
		t.Fatal(err)
	}
	return role
}

// people adds members to weekend-hackers with these roles, by handle.
func people(t *testing.T, s *Store, roles map[string]string) map[string]User {
	t.Helper()
	out := map[string]User{}
	for handle, role := range roles {
		u := user(t, s, handle)
		join(t, s, "weekend-hackers", u, role)
		out[handle] = u
	}
	return out
}

func TestCreateInvite(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	p := people(t, s, map[string]string{
		"mo": api.RoleMaintainer, "mel": api.RoleMember, "cy": api.RoleContributor, "rae": api.RoleRequester,
	})
	eve := user(t, s, "eve")

	inv := invite(t, s, aisha, api.RoleMaintainer, 0)
	if !strings.HasPrefix(inv.Code, "ji_") || inv.Group != "weekend-hackers" || inv.Role != api.RoleMaintainer ||
		inv.CreatedBy != "aisha" || inv.MaxUses != 0 || inv.Uses != 0 {
		t.Fatalf("invite = %+v", inv)
	}
	if got := inv.ExpiresAt.Sub(inv.CreatedAt); got != 7*24*time.Hour {
		t.Fatalf("default expiry = %v, want 7 days", got)
	}
	// Only a hash of the code is kept.
	var hash []byte
	if err := s.db.QueryRow(`SELECT code_hash FROM invites WHERE id = ?`, inv.ID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(hash, hashToken(inv.Code)) {
		t.Fatal("stored hash doesn't match the code")
	}
	var leaks int
	s.db.QueryRow(`SELECT COUNT(*) FROM invites WHERE CAST(code_hash AS TEXT) LIKE '%' || ? || '%'`, inv.Code[3:]).Scan(&leaks)
	if leaks != 0 {
		t.Fatal("the code is stored in plain text")
	}

	// Maintainers invite everyone but maintainers.
	for _, role := range []string{api.RoleMember, api.RoleContributor, api.RoleRequester} {
		if inv := invite(t, s, p["mo"], role, 0); inv.Role != role {
			t.Fatalf("maintainer's %s invite = %+v", role, inv)
		}
	}
	_, err := s.CreateInvite(ctx, p["mo"], "weekend-hackers", api.CreateInviteRequest{Role: api.RoleMaintainer})
	wantKind(t, err, ErrForbidden)

	// Members, contributors and requesters can't invite; outsiders can't see the group.
	for _, u := range []User{p["mel"], p["cy"], p["rae"]} {
		_, err := s.CreateInvite(ctx, u, "weekend-hackers", api.CreateInviteRequest{Role: api.RoleRequester})
		wantKind(t, err, ErrForbidden)
	}
	_, err = s.CreateInvite(ctx, eve, "weekend-hackers", api.CreateInviteRequest{Role: api.RoleMember})
	wantKind(t, err, ErrNotFound)

	// Bad requests.
	for _, req := range []api.CreateInviteRequest{
		{Role: api.RoleOwner},
		{Role: api.RoleViewer},
		{Role: "admin"},
		{Role: api.RoleMember, ExpiresIn: 31 * 24 * 3600},
		{Role: api.RoleMember, ExpiresIn: -1},
		{Role: api.RoleMember, MaxUses: -1},
	} {
		_, err := s.CreateInvite(ctx, aisha, "weekend-hackers", req)
		wantKind(t, err, ErrInvalid)
	}
	_, err = s.CreateInvite(ctx, aisha, "aisha", api.CreateInviteRequest{Role: api.RoleMember})
	wantKind(t, err, ErrInvalid) // a person, not a group

	// The role defaults to member; expiry and uses are honoured.
	inv, err = s.CreateInvite(ctx, aisha, "weekend-hackers", api.CreateInviteRequest{ExpiresIn: 3600, MaxUses: 5})
	if err != nil || inv.Role != api.RoleMember || inv.ExpiresAt.Sub(inv.CreatedAt) != time.Hour || inv.MaxUses != 5 {
		t.Fatalf("invite = %+v, %v", inv, err)
	}
}

func TestAcceptInvite(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	ben, cy := user(t, s, "ben"), user(t, s, "cy")
	inv := invite(t, s, aisha, api.RoleMember, 0)

	// Anyone with the link sees what it offers, signed in or not.
	for _, u := range []User{{}, ben} {
		p, err := s.InvitePreview(ctx, u, inv.Code)
		if err != nil || p.Group != "weekend-hackers" || p.Role != api.RoleMember || p.InvitedBy.Handle != "aisha" ||
			p.InvitedBy.Role != api.RoleOwner || p.Members != 1 || len(p.People) != 1 || p.Visibility != "private" ||
			p.CurrentRole != "" || !p.ExpiresAt.Equal(inv.ExpiresAt) {
			t.Fatalf("preview = %+v, %v", p, err)
		}
	}
	for _, code := range []string{"", "ji_nope", "jt_" + inv.Code[3:], inv.Code + "x"} {
		_, err := s.InvitePreview(ctx, ben, code)
		wantKind(t, err, ErrNotFound)
		_, err = s.AcceptInvite(ctx, ben, code)
		wantKind(t, err, ErrNotFound)
	}
	_, err := s.AcceptInvite(ctx, User{}, inv.Code)
	wantKind(t, err, ErrUnauthorized)

	g, err := s.AcceptInvite(ctx, ben, inv.Code)
	if err != nil || g.Handle != "weekend-hackers" || g.Role != api.RoleMember || g.Members != 2 {
		t.Fatalf("accept = %+v, %v", g, err)
	}
	if p, _ := s.InvitePreview(ctx, ben, inv.Code); p.CurrentRole != api.RoleMember {
		t.Fatalf("preview for a member says current role %q", p.CurrentRole)
	}
	// Accepting again changes nothing and uses nothing up.
	if g, err := s.AcceptInvite(ctx, ben, inv.Code); err != nil || g.Role != api.RoleMember {
		t.Fatalf("accept again = %+v, %v", g, err)
	}
	invites, _ := s.ListInvites(ctx, aisha, "weekend-hackers")
	if len(invites) != 1 || invites[0].Uses != 1 || invites[0].Code != "" {
		t.Fatalf("invites = %+v", invites)
	}

	// Someone already in the group keeps the higher role...
	if _, err := s.AcceptInvite(ctx, aisha, invite(t, s, aisha, api.RoleRequester, 0).Code); err != nil {
		t.Fatal(err)
	}
	if roleOf(t, s, aisha) != api.RoleOwner {
		t.Fatal("an owner who accepted a requester invite was demoted")
	}
	// ...and is promoted by an invite to a higher one.
	join(t, s, "weekend-hackers", cy, api.RoleRequester)
	if g, err := s.AcceptInvite(ctx, cy, invite(t, s, aisha, api.RoleMaintainer, 0).Code); err != nil || g.Role != api.RoleMaintainer {
		t.Fatalf("promotion = %+v, %v", g, err)
	}

	var kinds []string
	rows, _ := s.db.Query(`SELECT kind || ':' || COALESCE(subject_id, 0) || ':' || detail FROM events WHERE kind LIKE 'invite.%' ORDER BY id`)
	for rows.Next() {
		var k string
		rows.Scan(&k)
		kinds = append(kinds, k)
	}
	rows.Close()
	want := []string{
		`invite.created:0:{"invite":1,"role":"member"}`,
		`invite.accepted:` + itoa(ben.ID) + `:{"invite":1,"role":"member"}`,
		`invite.created:0:{"invite":2,"role":"requester"}`,
		`invite.created:0:{"invite":3,"role":"maintainer"}`,
		`invite.accepted:` + itoa(cy.ID) + `:{"from":"requester","invite":3,"role":"maintainer"}`,
	}
	if strings.Join(kinds, "\n") != strings.Join(want, "\n") {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(kinds, "\n"), strings.Join(want, "\n"))
	}
}

func TestInviteExpiryUsesAndRevocation(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	clock := useFakeClock(s)
	ben, cy, dee := user(t, s, "ben"), user(t, s, "cy"), user(t, s, "dee")
	p := people(t, s, map[string]string{"mo": api.RoleMaintainer, "mel": api.RoleMember})

	// Expiry.
	short, err := s.CreateInvite(ctx, aisha, "weekend-hackers", api.CreateInviteRequest{Role: api.RoleMember, ExpiresIn: 3600})
	if err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Hour)
	_, err = s.InvitePreview(ctx, ben, short.Code)
	wantKind(t, err, ErrNotFound)
	if _, err = s.AcceptInvite(ctx, ben, short.Code); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("accepting an expired invite: %v", err)
	}
	if roleOf(t, s, ben) != "" {
		t.Fatal("an expired invite let ben in")
	}

	// Uses.
	once := invite(t, s, aisha, api.RoleContributor, 1)
	if _, err := s.AcceptInvite(ctx, ben, once.Code); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AcceptInvite(ctx, cy, once.Code); err == nil || !strings.Contains(err.Error(), "used up") {
		t.Fatalf("accepting a used-up invite: %v", err)
	}

	// Revocation, by owners and maintainers only.
	open := invite(t, s, aisha, api.RoleMember, 0)
	wantKind(t, s.RevokeInvite(ctx, p["mel"], "weekend-hackers", open.ID), ErrForbidden)
	wantKind(t, s.RevokeInvite(ctx, dee, "weekend-hackers", open.ID), ErrNotFound)
	if err := s.RevokeInvite(ctx, p["mo"], "weekend-hackers", open.ID); err != nil {
		t.Fatal(err)
	}
	wantKind(t, s.RevokeInvite(ctx, aisha, "weekend-hackers", open.ID), ErrNotFound) // already revoked
	if _, err = s.AcceptInvite(ctx, cy, open.Code); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("accepting a revoked invite: %v", err)
	}

	// An invite stops working once its maker can no longer hand out its role.
	byMo := invite(t, s, p["mo"], api.RoleMember, 0)
	if _, err := s.SetMemberRole(ctx, aisha, "weekend-hackers", "mo", api.RoleMember); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AcceptInvite(ctx, cy, byMo.Code); err == nil || !strings.Contains(err.Error(), "no longer") {
		t.Fatalf("accepting an invite from a demoted maintainer: %v", err)
	}

	// Listing shows only what can still be accepted, to owners and maintainers.
	live := invite(t, s, aisha, api.RoleRequester, 2)
	if _, err := s.SetMemberRole(ctx, aisha, "weekend-hackers", "mo", api.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	for _, u := range []User{aisha, p["mo"]} {
		invites, err := s.ListInvites(ctx, u, "weekend-hackers")
		if err != nil || len(invites) != 2 || invites[0].ID != live.ID || invites[1].ID != byMo.ID {
			t.Fatalf("invites = %+v, %v", invites, err)
		}
	}
	_, err = s.ListInvites(ctx, p["mel"], "weekend-hackers")
	wantKind(t, err, ErrForbidden)
	_, err = s.ListInvites(ctx, dee, "weekend-hackers")
	wantKind(t, err, ErrNotFound)
}

func TestSetMemberRole(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	p := people(t, s, map[string]string{
		"olu": api.RoleOwner, "mo": api.RoleMaintainer, "max": api.RoleMaintainer,
		"mel": api.RoleMember, "cy": api.RoleContributor, "rae": api.RoleRequester,
	})
	eve := user(t, s, "eve")
	set := func(actor User, handle, role string) error {
		t.Helper()
		m, err := s.SetMemberRole(ctx, actor, "weekend-hackers", handle, role)
		if err == nil && (m.Handle != handle || m.Role != role) {
			t.Fatalf("set %s to %s returned %+v", handle, role, m)
		}
		return err
	}

	// Maintainers move people among member, contributor and requester only.
	for _, step := range []struct{ handle, role string }{
		{"mel", api.RoleContributor}, {"mel", api.RoleRequester}, {"mel", api.RoleMember},
		{"cy", api.RoleMember}, {"rae", api.RoleContributor},
	} {
		if err := set(p["mo"], step.handle, step.role); err != nil {
			t.Fatalf("maintainer setting %s to %s: %v", step.handle, step.role, err)
		}
	}
	for _, step := range []struct{ handle, role string }{
		{"mel", api.RoleMaintainer}, {"mel", api.RoleOwner}, // can't promote past member
		{"max", api.RoleMember}, {"mo", api.RoleMember}, // can't touch maintainers, themselves included
		{"olu", api.RoleMember}, {"aisha", api.RoleRequester}, // or owners
	} {
		wantKind(t, set(p["mo"], step.handle, step.role), ErrForbidden)
	}

	// Members, contributors and requesters can't change roles.
	for _, u := range []User{p["mel"], p["cy"], p["rae"]} {
		wantKind(t, set(u, "rae", api.RoleMember), ErrForbidden)
	}
	wantKind(t, set(eve, "mel", api.RoleRequester), ErrNotFound)

	// Owners change anyone's role.
	for _, step := range []struct{ handle, role string }{
		{"mel", api.RoleMaintainer}, {"max", api.RoleRequester}, {"mo", api.RoleOwner}, {"mo", api.RoleMaintainer},
		{"olu", api.RoleMember}, {"olu", api.RoleOwner},
	} {
		if err := set(aisha, step.handle, step.role); err != nil {
			t.Fatalf("owner setting %s to %s: %v", step.handle, step.role, err)
		}
	}
	if err := set(p["olu"], "mel", api.RoleOwner); err != nil { // any owner, not just the primary
		t.Fatal(err)
	}

	// The primary owner can't be demoted, by anyone, themselves included.
	for _, u := range []User{aisha, p["olu"]} {
		err := set(u, "aisha", api.RoleMaintainer)
		wantKind(t, err, ErrConflict)
		if !strings.Contains(err.Error(), "primary owner") {
			t.Fatalf("err = %v", err)
		}
	}
	// A non-primary owner may step down while other owners remain.
	if err := set(p["olu"], "olu", api.RoleMember); err != nil {
		t.Fatal(err)
	}

	wantKind(t, set(aisha, "mel", api.RoleViewer), ErrInvalid)
	wantKind(t, set(aisha, "mel", "admin"), ErrInvalid)
	wantKind(t, set(aisha, "eve", api.RoleMember), ErrNotFound) // not a member
	wantKind(t, set(aisha, "nobody", api.RoleMember), ErrNotFound)

	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM events WHERE kind = 'member.role_changed' AND subject_id = ? AND detail = '{"from":"owner","to":"member"}'`,
		p["olu"].ID).Scan(&n)
	if n != 2 { // demoted by aisha, then stepping down himself
		t.Fatalf("olu's demotions were recorded %d times, want 2", n)
	}
}

func TestGroupKeepsAnOwner(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	p := people(t, s, map[string]string{"olu": api.RoleOwner, "mel": api.RoleMember})

	// Groups always have a primary owner, who is an owner, so the last-owner
	// rule shows itself only if that's ever missing.
	if _, err := s.db.Exec(`UPDATE groups SET primary_owner_id = NULL`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetMemberRole(ctx, aisha, "weekend-hackers", "olu", api.RoleMember); err != nil {
		t.Fatal(err)
	}
	_, err := s.SetMemberRole(ctx, aisha, "weekend-hackers", "aisha", api.RoleMember)
	wantKind(t, err, ErrConflict)
	if !strings.Contains(err.Error(), "last owner") {
		t.Fatalf("err = %v", err)
	}
	err = s.RemoveMember(ctx, aisha, "weekend-hackers", "aisha")
	wantKind(t, err, ErrConflict)
	if roleOf(t, s, aisha) != api.RoleOwner || roleOf(t, s, p["mel"]) != api.RoleMember {
		t.Fatal("roles changed")
	}
}

func TestRemoveMember(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	p := people(t, s, map[string]string{
		"olu": api.RoleOwner, "mo": api.RoleMaintainer, "max": api.RoleMaintainer,
		"mel": api.RoleMember, "cy": api.RoleContributor, "rae": api.RoleRequester,
		"mia": api.RoleMember, "cal": api.RoleContributor, "ria": api.RoleRequester,
	})
	eve := user(t, s, "eve")
	remove := func(actor User, handle string) error {
		t.Helper()
		return s.RemoveMember(ctx, actor, "weekend-hackers", handle)
	}

	// Members, contributors and requesters can't remove anyone.
	for _, u := range []User{p["mel"], p["cy"], p["rae"]} {
		wantKind(t, remove(u, "ria"), ErrForbidden)
	}
	wantKind(t, remove(eve, "ria"), ErrNotFound)

	// Maintainers remove members, contributors and requesters only.
	for _, h := range []string{"max", "mo", "olu", "aisha"} {
		wantKind(t, remove(p["mo"], h), ErrForbidden)
	}
	for _, h := range []string{"mel", "cy", "rae"} {
		if err := remove(p["mo"], h); err != nil {
			t.Fatalf("maintainer removing %s: %v", h, err)
		}
		if roleOf(t, s, p[h]) != "" {
			t.Fatalf("%s is still a member", h)
		}
	}
	wantKind(t, remove(p["mo"], "mel"), ErrNotFound) // already gone

	// Owners remove anyone but the primary owner.
	for _, h := range []string{"max", "mia", "cal", "ria"} {
		if err := remove(p["olu"], h); err != nil {
			t.Fatalf("owner removing %s: %v", h, err)
		}
	}
	for _, u := range []User{aisha, p["olu"]} {
		err := remove(u, "aisha")
		wantKind(t, err, ErrConflict)
		if !strings.Contains(err.Error(), "primary owner") {
			t.Fatalf("err = %v", err)
		}
	}
	if err := remove(aisha, "olu"); err != nil {
		t.Fatal(err)
	}
	if err := remove(aisha, "mo"); err != nil {
		t.Fatal(err)
	}
	members, _ := s.GroupMembers(ctx, aisha, "weekend-hackers")
	if len(members) != 1 || members[0].Handle != "aisha" {
		t.Fatalf("members = %+v", members)
	}

	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM events WHERE kind = 'member.removed' AND actor_id = ? AND subject_id = ? AND detail = '{"role":"maintainer"}'`,
		aisha.ID, p["mo"].ID).Scan(&n)
	if n != 1 {
		t.Fatal("mo's removal wasn't recorded")
	}
}

func TestRemovedMembersRunnersStop(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	if _, err := s.CreateGroup(ctx, aisha, api.CreateGroupRequest{Handle: "other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, aisha, api.CreateProjectRequest{Owner: "other", Name: "side"}); err != nil {
		t.Fatal(err)
	}
	ben, cy := user(t, s, "ben"), user(t, s, "cy")
	join(t, s, "weekend-hackers", ben, api.RoleContributor)
	join(t, s, "other", ben, api.RoleContributor)
	join(t, s, "weekend-hackers", cy, api.RoleMember)
	benRunner, _ := register(t, s, ben, "pc", "weekend-hackers/recipe-app", "other/side")
	cyRunner, _ := register(t, s, cy, "laptop")

	task := addTask(t, s, aisha, "first", "")
	c, ok := claim(t, s, benRunner)
	if !ok || c.Task.Number != task.Number {
		t.Fatal("ben's runner didn't get the task")
	}
	addTask(t, s, aisha, "second", "")

	if err := s.RemoveMember(ctx, aisha, "weekend-hackers", "ben"); err != nil {
		t.Fatal(err)
	}
	// The task ben's runner held goes back to the queue, and the runner
	// learns it lost it.
	if st := status(t, s, aisha, task.Number); st != api.StatusQueued {
		t.Fatalf("held task is %s, want queued", st)
	}
	_, err := s.Heartbeat(ctx, benRunner, c.AttemptID, lease)
	wantKind(t, err, ErrLeaseLost)
	// It gets none of the group's tasks, and isn't counted as its capacity.
	if _, ok := claim(t, s, benRunner); ok {
		t.Fatal("ben's runner claimed a task after he was removed")
	}
	runners, _ := s.ProjectRunners(ctx, aisha, "weekend-hackers", "recipe-app")
	if len(runners) != 1 || runners[0].Name != "cy/laptop" {
		t.Fatalf("recipe-app runners = %+v", runners)
	}
	// It keeps serving the other group.
	mine, _ := s.ListRunners(ctx, ben)
	if len(mine) != 1 || fmtSlice(mine[0].Projects) != "[other/side]" {
		t.Fatalf("ben's runners = %+v", mine)
	}
	// And ben can't point it back at the group.
	_, _, err = s.RegisterRunner(ctx, ben, api.RegisterRunnerRequest{Name: "pc", Agent: "fake", Projects: []string{"weekend-hackers/recipe-app"}})
	wantKind(t, err, ErrNotFound)

	// Demoting to requester (who can't run tasks) detaches runners too.
	if _, ok := claim(t, s, cyRunner); !ok {
		t.Fatal("cy's runner didn't get a task")
	}
	if _, err := s.SetMemberRole(ctx, aisha, "weekend-hackers", "cy", api.RoleRequester); err != nil {
		t.Fatal(err)
	}
	if _, ok := claim(t, s, cyRunner); ok {
		t.Fatal("a requester's runner claimed a task")
	}
	if runners, _ := s.ProjectRunners(ctx, aisha, "weekend-hackers", "recipe-app"); len(runners) != 0 {
		t.Fatalf("recipe-app runners = %+v", runners)
	}
	tasks, _ := s.ListTasks(ctx, aisha, "weekend-hackers", "recipe-app", api.StatusQueued)
	if len(tasks) != 2 {
		t.Fatalf("queued tasks = %+v", tasks)
	}

	// Leaving does the same.
	join(t, s, "weekend-hackers", ben, api.RoleContributor)
	register(t, s, ben, "pc", "weekend-hackers/recipe-app", "other/side")
	if err := s.LeaveGroup(ctx, ben, "weekend-hackers"); err != nil {
		t.Fatal(err)
	}
	if mine, _ := s.ListRunners(ctx, ben); fmtSlice(mine[0].Projects) != "[other/side]" {
		t.Fatalf("after leaving, ben's runners = %+v", mine)
	}
}

func TestTransferPrimaryOwner(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	p := people(t, s, map[string]string{"olu": api.RoleOwner, "mo": api.RoleMaintainer})
	transfer := func(actor User, handle string) error {
		t.Helper()
		_, err := s.TransferPrimaryOwner(ctx, actor, "weekend-hackers", handle)
		return err
	}

	// Only the primary owner hands the group on, and only to another owner.
	wantKind(t, transfer(p["olu"], "olu"), ErrForbidden)
	wantKind(t, transfer(p["mo"], "mo"), ErrForbidden)
	wantKind(t, transfer(aisha, "mo"), ErrConflict)
	wantKind(t, transfer(aisha, "eve"), ErrNotFound)

	g, err := s.TransferPrimaryOwner(ctx, aisha, "weekend-hackers", "olu")
	if err != nil || g.PrimaryOwner != "olu" || g.Role != api.RoleOwner {
		t.Fatalf("transfer = %+v, %v", g, err)
	}
	// The old primary owner is now an ordinary owner; the new one is protected.
	_, err = s.SetMemberRole(ctx, aisha, "weekend-hackers", "olu", api.RoleMember)
	wantKind(t, err, ErrConflict)
	if _, err := s.SetMemberRole(ctx, p["olu"], "weekend-hackers", "aisha", api.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	if err := s.LeaveGroup(ctx, aisha, "weekend-hackers"); err != nil {
		t.Fatal(err)
	}

	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM events WHERE kind = 'group.primary_owner_changed' AND subject_id = ? AND detail = '{"from":"aisha","to":"olu"}'`,
		p["olu"].ID).Scan(&n)
	if n != 1 {
		t.Fatal("the transfer wasn't recorded")
	}
}

func TestMayManage(t *testing.T) {
	low := []string{api.RoleMember, api.RoleContributor, api.RoleRequester}
	for _, r := range append([]string{api.RoleOwner, api.RoleMaintainer}, low...) {
		if !mayManage(api.RoleOwner, r) {
			t.Errorf("owners should manage %s", r)
		}
	}
	for _, r := range low {
		if !mayManage(api.RoleMaintainer, r) || !mayInvite(api.RoleMaintainer, r) {
			t.Errorf("maintainers should manage and invite %s", r)
		}
	}
	for _, r := range []string{api.RoleOwner, api.RoleMaintainer, api.RoleViewer} {
		if mayManage(api.RoleMaintainer, r) {
			t.Errorf("maintainers shouldn't manage %s", r)
		}
	}
	for _, actor := range append(low, api.RoleViewer, "") {
		if mayManage(actor, api.RoleRequester) || mayInvite(actor, api.RoleRequester) {
			t.Errorf("%q shouldn't manage or invite anyone", actor)
		}
	}
	if mayInvite(api.RoleOwner, api.RoleOwner) || !mayInvite(api.RoleOwner, api.RoleMaintainer) || mayInvite(api.RoleMaintainer, api.RoleMaintainer) {
		t.Error("invite rules for owners and maintainers")
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
