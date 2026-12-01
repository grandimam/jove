package store

import (
	"context"
	"slices"
	"testing"

	"jove.run/jove/internal/api"
)

func TestProfileShowsOnlyWorkTheViewerCanSee(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t) // weekend-hackers/recipe-app, private
	ben, eve := user(t, s, "ben"), user(t, s, "eve")
	join(t, s, "weekend-hackers", ben, api.RoleMember)

	// aisha's runner finishes two tasks in the private group; one gets a PR
	// that merges.
	r, _ := register(t, s, aisha, "macbook")
	for _, title := range []string{"Add search", "Fix login"} {
		addTask(t, s, aisha, title, "")
		c, ok := claim(t, s, r)
		if !ok {
			t.Fatal("nothing to claim")
		}
		if _, err := s.CompleteAttempt(ctx, r, c.AttemptID, api.CompleteRequest{Summary: "done"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE task_attempts SET pr_state = 'merged', pr_number = 7, pr_url = 'https://github.com/x/y/pull/7' WHERE id = (SELECT MIN(id) FROM task_attempts)`); err != nil {
		t.Fatal(err)
	}

	// Strangers can't see someone who's only in private groups.
	for _, u := range []User{eve, {}} {
		_, err := s.Person(ctx, u, "aisha")
		wantKind(t, err, ErrNotFound)
	}

	// aisha sees all of it, and so does ben, who's in the group with her.
	for _, u := range []User{aisha, ben} {
		p, err := s.Person(ctx, u, "aisha")
		if err != nil {
			t.Fatalf("%s viewing aisha: %v", u.Handle, err)
		}
		pr := p.Profile
		if pr.Completed != 2 || pr.PRsMerged != 1 || !slices.Equal(pr.Agents, []string{"fake"}) {
			t.Fatalf("%s sees totals %+v", u.Handle, pr)
		}
		if len(pr.Groups) != 1 || pr.Groups[0].Handle != "weekend-hackers" || pr.Groups[0].Visibility != "private" || pr.Groups[0].Role != api.RoleOwner {
			t.Fatalf("%s sees groups %+v", u.Handle, pr.Groups)
		}
		if len(pr.Projects) != 1 || pr.Projects[0].Project != "weekend-hackers/recipe-app" || pr.Projects[0].Completed != 2 {
			t.Fatalf("%s sees projects %+v", u.Handle, pr.Projects)
		}
		if len(pr.Recent) != 2 || pr.Recent[0].Title != "Fix login" || pr.Recent[0].PR != nil ||
			pr.Recent[1].PR == nil || pr.Recent[1].PR.State != api.PRMerged || pr.Recent[1].PR.Number != 7 {
			t.Fatalf("%s sees recent %+v", u.Handle, pr.Recent)
		}
	}

	// Made public, the group's work shows to everyone.
	if _, err := s.UpdateGroup(ctx, aisha, "weekend-hackers", api.UpdateGroupRequest{Visibility: ptr("public")}); err != nil {
		t.Fatal(err)
	}
	p, err := s.Person(ctx, User{}, "aisha")
	if err != nil || p.Profile.Completed != 2 || len(p.Profile.Groups) != 1 || len(p.Profile.Recent) != 2 {
		t.Fatalf("anonymous view of a public contributor = %+v, %v", p.Profile, err)
	}

	// A second, private group stays hidden from people outside it.
	if _, err := s.CreateGroup(ctx, aisha, api.CreateGroupRequest{Handle: "secret-club"}); err != nil {
		t.Fatal(err)
	}
	p, _ = s.Person(ctx, eve, "aisha")
	if len(p.Profile.Groups) != 1 || p.Profile.Groups[0].Handle != "weekend-hackers" {
		t.Fatalf("eve sees groups %+v", p.Profile.Groups)
	}
	p, _ = s.Person(ctx, aisha, "aisha")
	if len(p.Profile.Groups) != 2 {
		t.Fatalf("aisha sees her groups %+v", p.Profile.Groups)
	}
}
