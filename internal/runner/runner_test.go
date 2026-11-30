package runner_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/client"
	"jove.run/jove/internal/runner"
	"jove.run/jove/internal/runner/agents"
	"jove.run/jove/internal/server"
	"jove.run/jove/internal/store"
)

const proj = "weekend-hackers/recipe-app"

// env is a server with one project, plus the person's client.
type env struct {
	t *testing.T
	c *client.Client
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	dev, _ := st.EnsureUser(ctx, "dev")
	srv := server.New(server.Config{
		Store: st, DevUser: dev, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Lease: 300 * time.Millisecond, // heartbeats every 100ms
	})
	go srv.Run(ctx)
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	t.Cleanup(srv.Stop)

	c := client.New(hs.URL)
	if _, err := c.CreateGroup(ctx, api.CreateGroupRequest{Handle: "weekend-hackers"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateProject(ctx, api.CreateProjectRequest{Owner: "weekend-hackers", Name: "recipe-app"}); err != nil {
		t.Fatal(err)
	}
	return &env{t: t, c: c}
}

func (e *env) add(title string) api.Task {
	e.t.Helper()
	task, err := e.c.CreateTask(context.Background(), "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: title})
	if err != nil {
		e.t.Fatal(err)
	}
	return task
}

func (e *env) task(n int64) api.TaskDetail {
	e.t.Helper()
	d, err := e.c.GetTask(context.Background(), "weekend-hackers", "recipe-app", n)
	if err != nil {
		e.t.Fatal(err)
	}
	return d
}

func (e *env) waitFor(n int64, status string) {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if e.task(n).Status == status {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatalf("task #%d never became %s (it's %s)", n, status, e.task(n).Status)
}

// safeBuffer is an io.Writer the runner and the test can share.
type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// start registers a runner and runs it in the background. The returned
// function stops it and waits for Run's result.
func (e *env) start(name string, agent agents.Agent, maxTasks int) (out *safeBuffer, stop func() error) {
	e.t.Helper()
	reg, err := e.c.RegisterRunner(context.Background(), api.RegisterRunnerRequest{Name: name, Agent: agent.Name(), Projects: []string{proj}})
	if err != nil {
		e.t.Fatal(err)
	}
	out = &safeBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		result <- runner.Run(ctx, runner.Config{
			Client: e.c.WithToken(reg.Token), Agent: agent, Out: out,
			Wait: 200 * time.Millisecond, MaxTasks: maxTasks,
		})
	}()
	var once sync.Once
	var runErr error
	stop = func() error {
		once.Do(func() {
			cancel()
			select {
			case runErr = <-result:
			case <-time.After(5 * time.Second):
				e.t.Fatal("runner didn't stop")
			}
		})
		return runErr
	}
	e.t.Cleanup(func() { stop() })
	return out, stop
}

func TestRunsTasksToDone(t *testing.T) {
	e := newEnv(t)
	for _, title := range []string{"one", "two", "three"} {
		e.add(title)
	}
	out, _ := e.start("macbook", &agents.Fake{Duration: 40 * time.Millisecond}, 0)
	for n := int64(1); n <= 3; n++ {
		e.waitFor(n, api.StatusDone)
	}
	d := e.task(1)
	if len(d.AttemptLog) != 1 || d.AttemptLog[0].Outcome != api.OutcomeSucceeded || !strings.Contains(d.AttemptLog[0].Summary, "pretended") {
		t.Fatalf("attempts = %+v", d.AttemptLog)
	}
	for _, want := range []string{"→ claimed " + proj + "#1", "fake: reading the spec", "✓ done " + proj + "#3"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestReportsFailure(t *testing.T) {
	e := newEnv(t)
	task := e.add("hopeless")
	out, _ := e.start("macbook", &agents.Fake{Duration: 20 * time.Millisecond, FailRate: 1}, 0)
	e.waitFor(task.Number, api.StatusFailed)
	if got := e.task(task.Number).AttemptLog[0].Error; !strings.Contains(got, "tests failed") {
		t.Fatalf("error = %q", got)
	}
	if !strings.Contains(out.String(), "✗ failed "+proj+"#1") {
		t.Errorf("output:\n%s", out)
	}
}

func TestLongTaskSurvivesManyLeases(t *testing.T) {
	e := newEnv(t)
	task := e.add("slow and steady")
	e.start("macbook", &agents.Fake{Duration: time.Second}, 0) // > 3 leases of 300ms
	e.waitFor(task.Number, api.StatusDone)
	if n := len(e.task(task.Number).AttemptLog); n != 1 {
		t.Fatalf("took %d attempts; heartbeats should have kept the first one alive", n)
	}
}

func TestCancelStopsTheAgent(t *testing.T) {
	e := newEnv(t)
	task := e.add("doomed")
	out, stop := e.start("macbook", &agents.Fake{Duration: time.Minute}, 0)
	e.waitFor(task.Number, api.StatusRunning)
	if _, err := e.c.CancelTask(context.Background(), "weekend-hackers", "recipe-app", task.Number); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(out.String(), "was canceled") {
		if time.Now().After(deadline) {
			t.Fatalf("runner never noticed the cancel:\n%s", out)
		}
		time.Sleep(20 * time.Millisecond)
	}
	stop()
	if e.task(task.Number).Status != api.StatusCanceled {
		t.Fatal("task should stay canceled")
	}
}

func TestShutdownHandsTheTaskBack(t *testing.T) {
	e := newEnv(t)
	task := e.add("interrupted")
	out, stop := e.start("macbook", &agents.Fake{Duration: time.Minute}, 0)
	e.waitFor(task.Number, api.StatusRunning)
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	d := e.task(task.Number)
	if d.Status != api.StatusQueued || d.AttemptLog[0].Outcome != api.OutcomeReleased {
		t.Fatalf("after shutdown: %s, attempts %+v", d.Status, d.AttemptLog)
	}
	if !strings.Contains(out.String(), "↩ handed "+proj+"#1 back") {
		t.Errorf("output:\n%s", out)
	}

	// Another runner picks it up.
	e.start("desktop", &agents.Fake{Duration: 20 * time.Millisecond}, 0)
	e.waitFor(task.Number, api.StatusDone)
}

func TestReplacedRunnerStops(t *testing.T) {
	e := newEnv(t)
	_, stop := e.start("macbook", &agents.Fake{}, 0)
	time.Sleep(50 * time.Millisecond)
	// Same name again: the first process's token stops working.
	if _, err := e.c.RegisterRunner(context.Background(), api.RegisterRunnerRequest{Name: "macbook", Agent: "fake", Projects: []string{proj}}); err != nil {
		t.Fatal(err)
	}
	// Its held poll (200ms) ends, and the next one is refused; give it ample
	// time so stop() collects that result rather than causing a clean exit.
	time.Sleep(time.Second)
	if err := stop(); !errors.Is(err, runner.ErrReplaced) {
		t.Fatalf("Run = %v, want ErrReplaced", err)
	}
}

func TestMaxTasks(t *testing.T) {
	e := newEnv(t)
	e.add("one")
	e.add("two")
	out, stop := e.start("macbook", &agents.Fake{Duration: 10 * time.Millisecond}, 1)
	e.waitFor(1, api.StatusDone)
	time.Sleep(300 * time.Millisecond)
	stop()
	if e.task(2).Status != api.StatusQueued || !strings.Contains(out.String(), "finished 1 task(s)") {
		t.Fatalf("task 2 is %s; output:\n%s", e.task(2).Status, out)
	}
}
