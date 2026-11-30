package store

import (
	"context"
	"testing"

	"jove.run/jove/internal/api"
)

func TestPublicGroups(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t) // weekend-hackers/recipe-app, private
	ben, eve := user(t, s, "ben"), user(t, s, "eve")
	anon := User{}
	addTask(t, s, aisha, "public work", "")

	// Private: invisible to outsiders and anonymous visitors alike.
	for _, u := range []User{eve, anon} {
		_, err := s.GetGroup(ctx, u, "weekend-hackers")
		wantKind(t, err, ErrNotFound)
	}
	_, err := s.UpdateGroup(ctx, ben, "weekend-hackers", api.UpdateGroupRequest{Visibility: ptr("public")})
	wantKind(t, err, ErrNotFound) // ben can't even see it

	desc := "We cook with agents"
	g, err := s.UpdateGroup(ctx, aisha, "weekend-hackers", api.UpdateGroupRequest{Visibility: ptr("public"), Description: &desc})
	if err != nil || g.Visibility != "public" || g.JoinPolicy != "open" || g.Description != desc || g.Members != 1 || g.Projects != 1 {
		t.Fatalf("made public = %+v, %v", g, err)
	}

	// Public: anyone can look, read-only.
	for _, u := range []User{eve, anon} {
		g, err := s.GetGroup(ctx, u, "weekend-hackers")
		if err != nil || g.Role != api.RoleViewer {
			t.Fatalf("viewer group = %+v, %v", g, err)
		}
		if ps, err := s.ListProjects(ctx, u, "weekend-hackers"); err != nil || len(ps) != 1 {
			t.Fatalf("viewer projects = %+v, %v", ps, err)
		}
		if ts, err := s.ListTasks(ctx, u, "weekend-hackers", "recipe-app", ""); err != nil || len(ts) != 1 {
			t.Fatalf("viewer tasks = %+v, %v", ts, err)
		}
		if _, err := s.Insights(ctx, u, "weekend-hackers", "", 7, 0); err != nil {
			t.Fatalf("viewer insights: %v", err)
		}
	}
	_, err = s.CreateTask(ctx, eve, "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: "sneaky"})
	wantKind(t, err, ErrForbidden)
	_, _, err = s.RegisterRunner(ctx, eve, api.RegisterRunnerRequest{Name: "pc", Agent: "fake", Projects: []string{"weekend-hackers/recipe-app"}})
	wantKind(t, err, ErrForbidden) // join first
	_, err = s.UpdateGroup(ctx, eve, "weekend-hackers", api.UpdateGroupRequest{Description: ptr("mine now")})
	wantKind(t, err, ErrForbidden)

	// Joining makes you a contributor: you run tasks but don't add them.
	g, err = s.JoinGroup(ctx, eve, "weekend-hackers")
	if err != nil || g.Role != api.RoleContributor || g.Members != 2 {
		t.Fatalf("join = %+v, %v", g, err)
	}
	if _, _, err := s.RegisterRunner(ctx, eve, api.RegisterRunnerRequest{Name: "pc", Agent: "fake", Projects: []string{"weekend-hackers/recipe-app"}}); err != nil {
		t.Fatalf("contributor runner: %v", err)
	}
	_, err = s.CreateTask(ctx, eve, "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: "still no"})
	wantKind(t, err, ErrForbidden)
	if groups, _ := s.ListGroups(ctx, eve); len(groups) != 1 {
		t.Fatalf("eve's groups = %+v", groups)
	}

	if err := s.LeaveGroup(ctx, eve, "weekend-hackers"); err != nil {
		t.Fatal(err)
	}
	wantKind(t, s.LeaveGroup(ctx, aisha, "weekend-hackers"), ErrConflict) // primary owner stays

	// Private again: closed to new joins and to viewers.
	if _, err := s.UpdateGroup(ctx, aisha, "weekend-hackers", api.UpdateGroupRequest{Visibility: ptr("private")}); err != nil {
		t.Fatal(err)
	}
	_, err = s.JoinGroup(ctx, eve, "weekend-hackers")
	wantKind(t, err, ErrNotFound)
	_, err = s.UpdateGroup(ctx, aisha, "weekend-hackers", api.UpdateGroupRequest{Visibility: ptr("secret")})
	wantKind(t, err, ErrInvalid)
}

func TestExplore(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	ben, chen := user(t, s, "ben"), user(t, s, "chen")
	if _, err := s.CreateGroup(ctx, ben, api.CreateGroupRequest{Handle: "oss-parser", DisplayName: "Parser crew"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateGroup(ctx, ben, "oss-parser", api.UpdateGroupRequest{Visibility: ptr("public"), Description: ptr("A fast 100%_parser")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.JoinGroup(ctx, chen, "oss-parser"); err != nil {
		t.Fatal(err)
	}

	groups, err := s.ExploreGroups(ctx, chen, "")
	if err != nil || len(groups) != 1 || groups[0].Handle != "oss-parser" || groups[0].Members != 2 || groups[0].Role != api.RoleContributor {
		t.Fatalf("explore groups = %+v, %v", groups, err)
	}
	for q, want := range map[string]int{"parser": 1, "crew": 1, "100%_": 1, "%": 1, "z%z": 0, "p_rser": 0, "weekend": 0} {
		if got, _ := s.ExploreGroups(ctx, User{}, q); len(got) != want {
			t.Errorf("search %q found %d, want %d", q, len(got), want)
		}
	}

	people, err := s.ExplorePeople(ctx, "")
	if err != nil || len(people) != 2 || people[0].Handle != "ben" || len(people[0].Groups) != 1 {
		t.Fatalf("explore people = %+v, %v", people, err)
	}
	for _, p := range people {
		if p.Handle == "aisha" {
			t.Fatal("aisha is only in a private group but was listed")
		}
	}
	if got, _ := s.ExplorePeople(ctx, "che"); len(got) != 1 || got[0].Handle != "chen" {
		t.Fatalf("people search = %+v", got)
	}

	if p, err := s.Person(ctx, User{}, "ben"); err != nil || p.Handle != "ben" {
		t.Fatalf("ben's profile = %+v, %v", p, err)
	}
	_, err = s.Person(ctx, ben, "aisha")
	wantKind(t, err, ErrNotFound)
	if me, err := s.Person(ctx, aisha, "aisha"); err != nil || me.Handle != "aisha" {
		t.Fatalf("own profile = %+v, %v", me, err)
	}
}

func ptr(s string) *string { return &s }

func TestGroupMembers(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t) // weekend-hackers, private, aisha owns it
	eve := user(t, s, "eve")
	anon := User{}

	// Private groups keep their members to themselves.
	for _, u := range []User{eve, anon} {
		_, err := s.GroupMembers(ctx, u, "weekend-hackers")
		wantKind(t, err, ErrNotFound)
	}
	if _, err := s.UpdateGroup(ctx, aisha, "weekend-hackers", api.UpdateGroupRequest{Visibility: ptr("public")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.JoinGroup(ctx, eve, "weekend-hackers"); err != nil {
		t.Fatal(err)
	}

	// Public: anyone sees who's in it, owners first.
	members, err := s.GroupMembers(ctx, anon, "weekend-hackers")
	if err != nil || len(members) != 2 || members[0].Handle != "aisha" || members[0].Role != api.RoleOwner ||
		members[1].Handle != "eve" || members[1].Role != api.RoleContributor {
		t.Fatalf("members = %+v, %v", members, err)
	}
	g, err := s.GetGroup(ctx, anon, "weekend-hackers")
	if err != nil || len(g.People) != 2 || g.People[0].Handle != "aisha" {
		t.Fatalf("group people = %+v, %v", g.People, err)
	}
	cards, err := s.ExploreGroups(ctx, anon, "")
	if err != nil || len(cards) != 1 || len(cards[0].People) != 2 {
		t.Fatalf("card people = %+v, %v", cards, err)
	}
	groups, err := s.ListGroups(ctx, eve)
	if err != nil || len(groups) != 1 || len(groups[0].People) != 2 {
		t.Fatalf("listed people = %+v, %v", groups, err)
	}
	_, err = s.GroupMembers(ctx, aisha, "aisha")
	wantKind(t, err, ErrInvalid) // a person, not a group
}
