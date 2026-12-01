package store

import (
	"context"
	"testing"

	"jove.run/jove/internal/api"
)

func TestRunnersReportTheirSandbox(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	list := func() map[string]api.Runner {
		t.Helper()
		runners, err := s.ListRunners(ctx, aisha)
		if err != nil {
			t.Fatal(err)
		}
		byName := map[string]api.Runner{}
		for _, r := range runners {
			byName[r.Name] = r
		}
		return byName
	}

	for _, req := range []api.RegisterRunnerRequest{
		{Name: "mac", Sandbox: api.SandboxSeatbelt},
		{Name: "linux", Sandbox: api.SandboxBubblewrap},
		{Name: "old"}, // an older runner reports nothing
		{Name: "bare", Sandbox: api.SandboxNone},
		{Name: "reckless", Sandbox: api.SandboxNone, UnsafeNoSandbox: true},
		{Name: "careful", Sandbox: api.SandboxSeatbelt, UnsafeNoSandbox: true}, // means nothing with a sandbox
	} {
		registerWith(t, s, aisha, req)
	}
	// A runner row from before runners reported a sandbox.
	if _, err := s.db.Exec(`INSERT INTO runners (user_id, name, agent, token_hash, created_at) VALUES (?, 'ancient', 'fake', x'00', 0)`, aisha.ID); err != nil {
		t.Fatal(err)
	}

	got := list()
	for name, want := range map[string]struct {
		mode   string
		unsafe bool
	}{
		"mac":      {api.SandboxSeatbelt, false},
		"linux":    {api.SandboxBubblewrap, false},
		"old":      {api.SandboxNone, false},
		"bare":     {api.SandboxNone, false},
		"reckless": {api.SandboxNone, true},
		"careful":  {api.SandboxSeatbelt, false},
		"ancient":  {api.SandboxNone, false},
	} {
		r := got["aisha/"+name]
		if r.Sandbox != want.mode || r.UnsafeNoSandbox != want.unsafe {
			t.Errorf("%s: sandbox %q, unsafe %v; want %q, %v", name, r.Sandbox, r.UnsafeNoSandbox, want.mode, want.unsafe)
		}
	}

	// Registering again replaces what the runner reported.
	registerWith(t, s, aisha, api.RegisterRunnerRequest{Name: "reckless", Sandbox: api.SandboxSeatbelt})
	if r := list()["aisha/reckless"]; r.Sandbox != api.SandboxSeatbelt || r.UnsafeNoSandbox {
		t.Errorf("after re-registering: %+v", r)
	}

	// Other members see it on the project's runners too.
	ben := user(t, s, "ben")
	join(t, s, "weekend-hackers", ben, api.RoleMember)
	runners, err := s.ProjectRunners(ctx, ben, "weekend-hackers", "recipe-app")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runners {
		if r.Name == "aisha/mac" && r.Sandbox != api.SandboxSeatbelt {
			t.Errorf("ben sees %+v", r)
		}
	}

	_, _, err = s.RegisterRunner(ctx, aisha, api.RegisterRunnerRequest{Name: "odd", Agent: "fake", Projects: []string{"weekend-hackers/recipe-app"}, Sandbox: "docker"})
	wantKind(t, err, ErrInvalid)
}

func TestPublicGroupTasksNeedASandbox(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	makePublic := func(public bool) {
		t.Helper()
		v := map[bool]string{true: "public", false: "private"}[public]
		if _, err := s.UpdateGroup(ctx, aisha, "weekend-hackers", api.UpdateGroupRequest{Visibility: &v}); err != nil {
			t.Fatal(err)
		}
	}
	bare := registerWith(t, s, aisha, api.RegisterRunnerRequest{Name: "bare", Sandbox: api.SandboxNone})
	old := registerWith(t, s, aisha, api.RegisterRunnerRequest{Name: "old"})
	boxed := registerWith(t, s, aisha, api.RegisterRunnerRequest{Name: "boxed", Sandbox: api.SandboxSeatbelt})
	reckless := registerWith(t, s, aisha, api.RegisterRunnerRequest{Name: "reckless", UnsafeNoSandbox: true})

	makePublic(true)
	for _, title := range []string{"one", "two", "three"} {
		addTask(t, s, aisha, title, "")
	}
	// Without a sandbox, nothing: not even the group owner's own tasks.
	wantTitles(t, take(t, s, bare, -1))
	wantTitles(t, take(t, s, old, -1))

	c, ok := claim(t, s, boxed)
	if !ok || c.Task.Title != "one" || !c.Public {
		t.Fatalf("sandboxed runner claimed %+v (public %v), %v", c.Task, c.Public, ok)
	}
	if _, err := s.CompleteAttempt(ctx, boxed, c.AttemptID, api.CompleteRequest{}); err != nil {
		t.Fatal(err)
	}
	wantTitles(t, take(t, s, reckless, 1), "two")

	// Once the group is private again, every runner may take its tasks.
	makePublic(false)
	c, ok = claim(t, s, bare)
	if !ok || c.Task.Title != "three" || c.Public {
		t.Fatalf("after going private: claimed %+v (public %v), %v", c.Task, c.Public, ok)
	}

	// Personal projects belong to no group, so they never need one.
	if _, err := s.CreateProject(ctx, aisha, api.CreateProjectRequest{Owner: "aisha", Name: "side"}); err != nil {
		t.Fatal(err)
	}
	solo := registerWith(t, s, aisha, api.RegisterRunnerRequest{Name: "solo", Projects: []string{"aisha/side"}})
	if _, err := s.CreateTask(ctx, aisha, "aisha", "side", api.CreateTaskRequest{Title: "mine"}); err != nil {
		t.Fatal(err)
	}
	wantTitles(t, take(t, s, solo, -1), "mine")
}
