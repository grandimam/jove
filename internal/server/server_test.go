package server_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/client"
	"jove.run/jove/internal/server"
	"jove.run/jove/internal/store"
)

func newServer(t *testing.T) (*client.Client, string) {
	c, url, _ := newServerWith(t, server.Config{})
	return c, url
}

// newServerWith starts a server with cfg (store, user and logger filled in)
// and its lease sweeper. A test can bring its own cfg.Store.
func newServerWith(t *testing.T, cfg server.Config) (*client.Client, string, *server.Server) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st := cfg.Store
	if st == nil {
		var err error
		if st, err = store.Open(ctx, ":memory:"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
	}
	dev, err := st.EnsureUser(ctx, "dev")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Store, cfg.DevUser, cfg.Version = st, dev, "test"
	cfg.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	api := server.New(cfg)
	go api.Run(ctx)
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	t.Cleanup(api.Stop)
	return client.New(srv.URL), srv.URL, api
}

func wantStatus(t *testing.T, err error, status int, code string) {
	t.Helper()
	var e *client.Error
	if !errors.As(err, &e) || e.Status != status || e.Code != code {
		t.Fatalf("err = %#v, want %d %s", err, status, code)
	}
}

func TestAPI(t *testing.T) {
	ctx := context.Background()
	c, _ := newServer(t)

	if h, err := c.Health(ctx); err != nil || h.Status != "ok" || h.Version != "test" {
		t.Fatalf("health = %+v, %v", h, err)
	}

	g, err := c.CreateGroup(ctx, api.CreateGroupRequest{Handle: "weekend-hackers", DisplayName: "Weekend Hackers"})
	if err != nil || g.Role != api.RoleOwner {
		t.Fatalf("CreateGroup = %+v, %v", g, err)
	}
	_, err = c.CreateGroup(ctx, api.CreateGroupRequest{Handle: "weekend-hackers"})
	wantStatus(t, err, http.StatusConflict, "conflict")
	_, err = c.CreateGroup(ctx, api.CreateGroupRequest{Handle: "admin"})
	wantStatus(t, err, http.StatusBadRequest, "invalid")

	p, err := c.CreateProject(ctx, api.CreateProjectRequest{Owner: "weekend-hackers", Name: "recipe-app", RepoURL: "https://github.com/weekend-hackers/recipe-app"})
	if err != nil || p.Ref() != "weekend-hackers/recipe-app" {
		t.Fatalf("CreateProject = %+v, %v", p, err)
	}
	if ps, err := c.ListProjects(ctx, "weekend-hackers"); err != nil || len(ps) != 1 {
		t.Fatalf("ListProjects = %+v, %v", ps, err)
	}

	task, err := c.CreateTask(ctx, "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: "Add search", Tags: []string{"backend"}})
	if err != nil || task.Ref() != "weekend-hackers/recipe-app#1" || task.Status != api.StatusQueued {
		t.Fatalf("CreateTask = %+v, %v", task, err)
	}
	_, err = c.CreateTask(ctx, "weekend-hackers", "nope", api.CreateTaskRequest{Title: "x"})
	wantStatus(t, err, http.StatusNotFound, "not_found")

	if tasks, err := c.ListTasks(ctx, "weekend-hackers", "recipe-app", api.StatusQueued); err != nil || len(tasks) != 1 {
		t.Fatalf("ListTasks = %+v, %v", tasks, err)
	}

	canceled, err := c.CancelTask(ctx, "weekend-hackers", "recipe-app", 1)
	if err != nil || canceled.Status != api.StatusCanceled {
		t.Fatalf("CancelTask = %+v, %v", canceled, err)
	}
	_, err = c.CancelTask(ctx, "weekend-hackers", "recipe-app", 1)
	wantStatus(t, err, http.StatusConflict, "conflict")

	d, err := c.GetTask(ctx, "weekend-hackers", "recipe-app", 1)
	if err != nil || len(d.History) != 2 {
		t.Fatalf("GetTask = %+v, %v", d, err)
	}
	_, err = c.GetTask(ctx, "weekend-hackers", "recipe-app", 2)
	wantStatus(t, err, http.StatusNotFound, "not_found")
}

func TestBadRequests(t *testing.T) {
	_, base := newServer(t)

	resp, err := http.Post(base+"/v1/groups", "application/json", strings.NewReader("{not json"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad JSON: status %d", resp.StatusCode)
	}

	resp, err = http.Get(base + "/v1/projects/a/b/tasks/abc")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("bad task number: status %d", resp.StatusCode)
	}

	resp, err = http.Get(base + "/v1/groups/whatever/nope")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown route: status %d", resp.StatusCode)
	}
}
