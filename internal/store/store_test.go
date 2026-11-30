package store

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"jove.run/jove/internal/api"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func user(t *testing.T, s *Store, handle string) User {
	t.Helper()
	u, err := s.EnsureUser(context.Background(), handle)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// setup creates aisha, her group weekend-hackers and its recipe-app project.
func setup(t *testing.T) (*Store, User) {
	t.Helper()
	ctx := context.Background()
	s := open(t)
	aisha := user(t, s, "aisha")
	if _, err := s.CreateGroup(ctx, aisha, api.CreateGroupRequest{Handle: "weekend-hackers"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, aisha, api.CreateProjectRequest{Owner: "weekend-hackers", Name: "recipe-app"}); err != nil {
		t.Fatal(err)
	}
	return s, aisha
}

func join(t *testing.T, s *Store, group string, u User, role string) {
	t.Helper()
	_, err := s.db.Exec(`
		INSERT INTO memberships (group_id, user_id, role, created_at)
		SELECT id, ?, ?, 0 FROM owners WHERE handle = ?`, u.ID, role, group)
	if err != nil {
		t.Fatal(err)
	}
}

func wantKind(t *testing.T, err, kind error) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Fatalf("err = %v, want %v", err, kind)
	}
}

func TestEnsureUserIsIdempotent(t *testing.T) {
	s := open(t)
	a, b := user(t, s, "aisha"), user(t, s, "aisha")
	if a != b {
		t.Fatalf("EnsureUser returned %v then %v", a, b)
	}
}

func TestCreateGroup(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	aisha := user(t, s, "aisha")

	g, err := s.CreateGroup(ctx, aisha, api.CreateGroupRequest{Handle: "weekend-hackers", DisplayName: " Weekend Hackers "})
	if err != nil {
		t.Fatal(err)
	}
	if g.Role != api.RoleOwner || g.DisplayName != "Weekend Hackers" || g.Visibility != "private" || g.JoinPolicy != "invite" {
		t.Fatalf("group = %+v", g)
	}

	_, err = s.CreateGroup(ctx, aisha, api.CreateGroupRequest{Handle: "weekend-hackers"})
	wantKind(t, err, ErrConflict)
	_, err = s.CreateGroup(ctx, aisha, api.CreateGroupRequest{Handle: "aisha"}) // users and groups share handles
	wantKind(t, err, ErrConflict)
	_, err = s.CreateGroup(ctx, aisha, api.CreateGroupRequest{Handle: "Bad Name"})
	wantKind(t, err, ErrInvalid)

	groups, err := s.ListGroups(ctx, aisha)
	if err != nil || len(groups) != 1 || groups[0].Handle != "weekend-hackers" {
		t.Fatalf("ListGroups = %+v, %v", groups, err)
	}
	ben := user(t, s, "ben")
	if groups, _ := s.ListGroups(ctx, ben); len(groups) != 0 {
		t.Fatalf("ben sees groups he isn't in: %+v", groups)
	}
}

func TestProjects(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)

	_, err := s.CreateProject(ctx, aisha, api.CreateProjectRequest{Owner: "weekend-hackers", Name: "recipe-app"})
	wantKind(t, err, ErrConflict)
	_, err = s.CreateProject(ctx, aisha, api.CreateProjectRequest{Owner: "weekend-hackers", Name: "x", RepoURL: "ftp://nope"})
	wantKind(t, err, ErrInvalid)
	_, err = s.CreateProject(ctx, aisha, api.CreateProjectRequest{Owner: "nobody", Name: "x"})
	wantKind(t, err, ErrNotFound)

	// Personal projects live under the user's own handle.
	if _, err := s.CreateProject(ctx, aisha, api.CreateProjectRequest{Owner: "aisha", Name: "side-project", RepoURL: "git@github.com:aisha/side.git"}); err != nil {
		t.Fatal(err)
	}
	all, err := s.ListProjects(ctx, aisha, "")
	if err != nil {
		t.Fatal(err)
	}
	var refs []string
	for _, p := range all {
		refs = append(refs, p.Ref())
	}
	if !slices.Equal(refs, []string{"aisha/side-project", "weekend-hackers/recipe-app"}) {
		t.Fatalf("ListProjects = %v", refs)
	}
	group, _ := s.ListProjects(ctx, aisha, "weekend-hackers")
	if len(group) != 1 {
		t.Fatalf("ListProjects(weekend-hackers) = %+v", group)
	}
}

func TestOutsidersCantSeePrivateGroups(t *testing.T) {
	ctx := context.Background()
	s, _ := setup(t)
	ben := user(t, s, "ben")

	// Every path reports "not found", so ben can't tell the projects exist.
	_, err := s.ListProjects(ctx, ben, "weekend-hackers")
	wantKind(t, err, ErrNotFound)
	_, err = s.CreateProject(ctx, ben, api.CreateProjectRequest{Owner: "weekend-hackers", Name: "sneaky"})
	wantKind(t, err, ErrNotFound)
	_, err = s.CreateTask(ctx, ben, "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: "hi"})
	wantKind(t, err, ErrNotFound)
	_, err = s.ListTasks(ctx, ben, "weekend-hackers", "recipe-app", "")
	wantKind(t, err, ErrNotFound)
	_, err = s.ListProjects(ctx, ben, "aisha") // nor another user's personal projects
	wantKind(t, err, ErrNotFound)
	if all, _ := s.ListProjects(ctx, ben, ""); len(all) != 0 {
		t.Fatalf("ben sees %+v", all)
	}
}

func TestRoles(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	ben, chen, dana := user(t, s, "ben"), user(t, s, "chen"), user(t, s, "dana")
	join(t, s, "weekend-hackers", ben, api.RoleMember)
	join(t, s, "weekend-hackers", chen, api.RoleContributor)
	join(t, s, "weekend-hackers", dana, api.RoleMaintainer)

	_, err := s.CreateProject(ctx, ben, api.CreateProjectRequest{Owner: "weekend-hackers", Name: "bens"})
	wantKind(t, err, ErrForbidden)
	if _, err := s.CreateProject(ctx, dana, api.CreateProjectRequest{Owner: "weekend-hackers", Name: "danas"}); err != nil {
		t.Fatalf("maintainer can't create project: %v", err)
	}

	// Contributors bring capacity but don't add work.
	_, err = s.CreateTask(ctx, chen, "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: "x"})
	wantKind(t, err, ErrForbidden)
	if _, err := s.ListTasks(ctx, chen, "weekend-hackers", "recipe-app", ""); err != nil {
		t.Fatalf("contributor can't see the board: %v", err)
	}

	// Members cancel their own tasks only; maintainers cancel anyone's.
	aishas, _ := s.CreateTask(ctx, aisha, "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: "aisha's"})
	bens, _ := s.CreateTask(ctx, ben, "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: "ben's"})
	_, err = s.CancelTask(ctx, ben, "weekend-hackers", "recipe-app", aishas.Number)
	wantKind(t, err, ErrForbidden)
	if _, err := s.CancelTask(ctx, ben, "weekend-hackers", "recipe-app", bens.Number); err != nil {
		t.Fatalf("member can't cancel own task: %v", err)
	}
	if _, err := s.CancelTask(ctx, dana, "weekend-hackers", "recipe-app", aishas.Number); err != nil {
		t.Fatalf("maintainer can't cancel: %v", err)
	}
}

func TestTasks(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	if _, err := s.CreateProject(ctx, aisha, api.CreateProjectRequest{Owner: "weekend-hackers", Name: "other"}); err != nil {
		t.Fatal(err)
	}

	t1, err := s.CreateTask(ctx, aisha, "weekend-hackers", "recipe-app", api.CreateTaskRequest{
		Title: "  Add search  ", Spec: "by ingredient", Tags: []string{"Backend", "backend", " hard "}, Priority: "high",
	})
	if err != nil {
		t.Fatal(err)
	}
	if t1.Number != 1 || t1.Title != "Add search" || t1.Status != api.StatusQueued || t1.CreatedBy != "aisha" ||
		t1.Priority != "high" || !slices.Equal(t1.Tags, []string{"backend", "hard"}) || t1.Spec != "by ingredient" {
		t.Fatalf("task = %+v", t1)
	}

	// Numbers count up per project.
	t2, _ := s.CreateTask(ctx, aisha, "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: "Two"})
	o1, _ := s.CreateTask(ctx, aisha, "weekend-hackers", "other", api.CreateTaskRequest{Title: "Other one"})
	if t2.Number != 2 || o1.Number != 1 {
		t.Fatalf("numbers: recipe-app#%d, other#%d", t2.Number, o1.Number)
	}
	if t2.Priority != api.PriorityNormal || t2.Tags == nil {
		t.Fatalf("defaults: %+v", t2)
	}

	for _, bad := range []api.CreateTaskRequest{
		{Title: "  "},
		{Title: "x", Priority: "urgent"},
		{Title: "x", Tags: []string{"no spaces"}},
	} {
		_, err := s.CreateTask(ctx, aisha, "weekend-hackers", "recipe-app", bad)
		wantKind(t, err, ErrInvalid)
	}

	list, err := s.ListTasks(ctx, aisha, "weekend-hackers", "recipe-app", "")
	if err != nil || len(list) != 2 || list[0].Number != 1 || list[0].Spec != "" {
		t.Fatalf("ListTasks = %+v, %v", list, err)
	}

	if _, err := s.CancelTask(ctx, aisha, "weekend-hackers", "recipe-app", 2); err != nil {
		t.Fatal(err)
	}
	_, err = s.CancelTask(ctx, aisha, "weekend-hackers", "recipe-app", 2)
	wantKind(t, err, ErrConflict)
	_, err = s.CancelTask(ctx, aisha, "weekend-hackers", "recipe-app", 99)
	wantKind(t, err, ErrNotFound)

	queued, _ := s.ListTasks(ctx, aisha, "weekend-hackers", "recipe-app", api.StatusQueued)
	if len(queued) != 1 || queued[0].Number != 1 {
		t.Fatalf("queued = %+v", queued)
	}
	_, err = s.ListTasks(ctx, aisha, "weekend-hackers", "recipe-app", "bogus")
	wantKind(t, err, ErrInvalid)

	d, err := s.GetTask(ctx, aisha, "weekend-hackers", "recipe-app", 2)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range d.History {
		kinds = append(kinds, e.Actor+":"+e.Kind)
	}
	if !slices.Equal(kinds, []string{"aisha:task.created", "aisha:task.canceled"}) {
		t.Fatalf("history = %v", kinds)
	}
}

func TestReopenKeepsDataAndSkipsMigrations(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "jove.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	aisha := user(t, s, "aisha")
	if _, err := s.CreateGroup(ctx, aisha, api.CreateGroupRequest{Handle: "g"}); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s.Close()
	if groups, _ := s.ListGroups(ctx, user(t, s, "aisha")); len(groups) != 1 {
		t.Fatalf("groups after reopen = %+v", groups)
	}
}
