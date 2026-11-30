package server_test

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/client"
	"jove.run/jove/internal/server"
)

// project sets up weekend-hackers/recipe-app.
func project(t *testing.T, c *client.Client) {
	t.Helper()
	ctx := context.Background()
	if _, err := c.CreateGroup(ctx, api.CreateGroupRequest{Handle: "weekend-hackers"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateProject(ctx, api.CreateProjectRequest{Owner: "weekend-hackers", Name: "recipe-app"}); err != nil {
		t.Fatal(err)
	}
}

func addTask(t *testing.T, c *client.Client, title string) api.Task {
	t.Helper()
	task, err := c.CreateTask(context.Background(), "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

// runnerClient registers a runner and returns a client that acts as it.
func runnerClient(t *testing.T, c *client.Client, name string) *client.Client {
	t.Helper()
	reg, err := c.RegisterRunner(context.Background(), api.RegisterRunnerRequest{Name: name, Agent: "fake", Projects: []string{"weekend-hackers/recipe-app"}})
	if err != nil {
		t.Fatal(err)
	}
	return c.WithToken(reg.Token)
}

func TestPollAnswersWhenATaskArrives(t *testing.T) {
	ctx := context.Background()
	c, _ := newServer(t)
	project(t, c)
	rc := runnerClient(t, c, "macbook")

	type result struct {
		claim api.Claim
		ok    bool
		err   error
		took  time.Duration
	}
	done := make(chan result)
	go func() {
		start := time.Now()
		claim, ok, err := rc.NextTask(ctx, 10*time.Second)
		done <- result{claim, ok, err, time.Since(start)}
	}()
	time.Sleep(100 * time.Millisecond) // let the poll park
	addTask(t, c, "wake up")

	r := <-done
	if r.err != nil || !r.ok || r.claim.Task.Title != "wake up" || r.claim.Task.Runner != "dev/macbook" {
		t.Fatalf("poll = %+v", r)
	}
	if r.took > 3*time.Second {
		t.Fatalf("poll took %s; it should answer as soon as the task arrives", r.took)
	}
}

func TestPollTimesOut(t *testing.T) {
	c, _ := newServer(t)
	project(t, c)
	rc := runnerClient(t, c, "macbook")
	start := time.Now()
	_, ok, err := rc.NextTask(context.Background(), 200*time.Millisecond)
	if err != nil || ok {
		t.Fatalf("empty poll = %v, %v", ok, err)
	}
	if took := time.Since(start); took < 200*time.Millisecond {
		t.Fatalf("poll returned after %s, before its wait", took)
	}
}

func TestConcurrentPollsNeverShareATask(t *testing.T) {
	c, _ := newServer(t)
	project(t, c)
	const runners, tasks = 6, 3
	var rcs []*client.Client
	for i := 0; i < runners; i++ {
		rcs = append(rcs, runnerClient(t, c, "r"+string(rune('a'+i))))
	}
	for i := 0; i < tasks; i++ {
		addTask(t, c, "task")
	}

	var mu sync.Mutex
	claimed := map[int64]int{}
	var wg sync.WaitGroup
	for _, rc := range rcs {
		wg.Add(1)
		go func(rc *client.Client) {
			defer wg.Done()
			claim, ok, err := rc.NextTask(context.Background(), 500*time.Millisecond)
			if err != nil {
				t.Error(err)
				return
			}
			if ok {
				mu.Lock()
				claimed[claim.Task.Number]++
				mu.Unlock()
			}
		}(rc)
	}
	wg.Wait()
	if len(claimed) != tasks {
		t.Fatalf("claimed %v, want each of %d tasks once", claimed, tasks)
	}
	for n, times := range claimed {
		if times != 1 {
			t.Fatalf("task #%d claimed %d times", n, times)
		}
	}
}

func TestRunnerEndpointsNeedAToken(t *testing.T) {
	c, base := newServer(t)
	for _, token := range []string{"", "jr_forged"} {
		_, _, err := c.WithToken(token).NextTask(context.Background(), 0)
		wantStatus(t, err, http.StatusUnauthorized, api.CodeUnauthorized)
	}
	resp, err := http.Post(base+"/v1/runner/attempts/1/heartbeat", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("heartbeat without token: %d", resp.StatusCode)
	}
}

func TestExpiredLeaseGoesToAnotherRunner(t *testing.T) {
	ctx := context.Background()
	c, _, _ := newServerWith(t, server.Config{Lease: 300 * time.Millisecond})
	project(t, c)
	dead, alive := runnerClient(t, c, "dead"), runnerClient(t, c, "alive")
	task := addTask(t, c, "survive a crash")

	if _, ok, err := dead.NextTask(ctx, 0); !ok || err != nil {
		t.Fatalf("claim: %v %v", ok, err)
	}
	// "dead" never heartbeats. Its lease runs out and the sweeper requeues
	// the task, which wakes "alive".
	claim, ok, err := alive.NextTask(ctx, 5*time.Second)
	if err != nil || !ok || claim.Task.Number != task.Number || claim.Attempt != 2 {
		t.Fatalf("second runner got %+v, %v, %v", claim, ok, err)
	}
	_, err = dead.Heartbeat(ctx, 1)
	wantStatus(t, err, http.StatusConflict, api.CodeLeaseLost)
}

func TestCancelReachesTheRunner(t *testing.T) {
	ctx := context.Background()
	c, _ := newServer(t)
	project(t, c)
	rc := runnerClient(t, c, "macbook")
	addTask(t, c, "never mind")
	claim, _, _ := rc.NextTask(ctx, 0)
	if _, err := rc.Heartbeat(ctx, claim.AttemptID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CancelTask(ctx, "weekend-hackers", "recipe-app", claim.Task.Number); err != nil {
		t.Fatal(err)
	}
	_, err := rc.Heartbeat(ctx, claim.AttemptID)
	wantStatus(t, err, http.StatusConflict, api.CodeCanceled)
}

func TestRetryWakesRunners(t *testing.T) {
	ctx := context.Background()
	c, _ := newServer(t)
	project(t, c)
	rc := runnerClient(t, c, "macbook")
	task := addTask(t, c, "try again")
	claim, _, _ := rc.NextTask(ctx, 0)
	if _, err := rc.FailAttempt(ctx, claim.AttemptID, api.FailRequest{Error: "nope"}); err != nil {
		t.Fatal(err)
	}

	got := make(chan api.Claim)
	go func() {
		claim, _, _ := rc.NextTask(ctx, 10*time.Second)
		got <- claim
	}()
	time.Sleep(100 * time.Millisecond)
	if _, err := c.RetryTask(ctx, "weekend-hackers", "recipe-app", task.Number); err != nil {
		t.Fatal(err)
	}
	select {
	case claim := <-got:
		if claim.Attempt != 2 {
			t.Fatalf("retry claim = %+v", claim)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("retrying didn't wake the waiting runner")
	}
}

func TestStopEndsHeldPolls(t *testing.T) {
	c, _, srv := newServerWith(t, server.Config{})
	project(t, c)
	rc := runnerClient(t, c, "macbook")
	done := make(chan struct{})
	go func() {
		rc.NextTask(context.Background(), 30*time.Second)
		close(done)
	}()
	time.Sleep(100 * time.Millisecond)
	srv.Stop()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop didn't release the held poll")
	}
}

func TestProjectRunners(t *testing.T) {
	ctx := context.Background()
	c, _ := newServer(t)
	project(t, c)
	runnerClient(t, c, "macbook")
	runners, err := c.ProjectRunners(ctx, "weekend-hackers", "recipe-app")
	if err != nil || len(runners) != 1 || runners[0].Name != "dev/macbook" || !runners[0].Online {
		t.Fatalf("ProjectRunners = %+v, %v", runners, err)
	}
	mine, err := c.ListRunners(ctx)
	if err != nil || len(mine) != 1 || len(mine[0].Projects) != 1 {
		t.Fatalf("ListRunners = %+v, %v", mine, err)
	}
}

func TestInsightsEndpoint(t *testing.T) {
	ctx := context.Background()
	c, _ := newServer(t)
	project(t, c)
	rc := runnerClient(t, c, "macbook")
	addTask(t, c, "one")
	claim, _, _ := rc.NextTask(ctx, 0)
	if _, err := rc.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{}); err != nil {
		t.Fatal(err)
	}
	for _, project := range []string{"", "recipe-app"} {
		in, err := c.Insights(ctx, "weekend-hackers", project, 7)
		if err != nil || in.Totals.Completed != 1 || len(in.Daily) != 7 || len(in.People) != 1 || in.People[0].Handle != "dev" {
			t.Fatalf("insights(%q) = %+v, %v", project, in.Totals, err)
		}
	}
	_, err := c.Insights(ctx, "nobody", "", 7)
	wantStatus(t, err, http.StatusNotFound, api.CodeNotFound)
}
