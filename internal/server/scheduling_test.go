package server_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/client"
	"jove.run/jove/internal/server"
	"jove.run/jove/internal/store"
)

// cappedRunner registers a runner that takes at most perDay tasks a day.
func cappedRunner(t *testing.T, c *client.Client, name string, perDay int) *client.Client {
	t.Helper()
	reg, err := c.RegisterRunner(context.Background(), api.RegisterRunnerRequest{
		Name: name, Agent: "fake", Projects: []string{"weekend-hackers/recipe-app"}, MaxTasksPerDay: perDay})
	if err != nil {
		t.Fatal(err)
	}
	if reg.Runner.MaxTasksPerDay != perDay {
		t.Fatalf("registered %+v", reg.Runner)
	}
	return c.WithToken(reg.Token)
}

// work claims the next task right away and completes it.
func work(t *testing.T, rc *client.Client, title string) {
	t.Helper()
	ctx := context.Background()
	claim, ok, err := rc.NextTask(ctx, 0)
	if err != nil || !ok || claim.Task.Title != title {
		t.Fatalf("claim = %+v, %v, %v; want %q", claim.Task, ok, err, title)
	}
	if _, err := rc.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{}); err != nil {
		t.Fatal(err)
	}
}

func TestCappedRunnerPollGetsNoWork(t *testing.T) {
	ctx := context.Background()
	c, _ := newServer(t)
	project(t, c)
	rc := cappedRunner(t, c, "macbook", 1)
	addTask(t, c, "one")
	addTask(t, c, "two")
	work(t, rc, "one")

	// At its cap, the runner's poll stays empty even when a new task wakes it.
	got := make(chan bool)
	go func() {
		_, ok, err := rc.NextTask(ctx, 500*time.Millisecond)
		if err != nil {
			t.Error(err)
		}
		got <- ok
	}()
	time.Sleep(100 * time.Millisecond)
	addTask(t, c, "three")
	if <-got {
		t.Fatal("a runner at its daily cap was handed a task")
	}

	mine, err := c.ListRunners(ctx)
	if err != nil || len(mine) != 1 || mine[0].CappedUntil == nil || mine[0].CappedBy != api.CapTasks {
		t.Fatalf("ListRunners = %+v, %v", mine, err)
	}
	if left := time.Until(*mine[0].CappedUntil); left < 23*time.Hour || left > 24*time.Hour {
		t.Fatalf("resting for %s; want about a day", left)
	}

	// The work goes to someone else's runner instead.
	work(t, runnerClient(t, c, "desktop"), "two")
}

func TestPollWakesWhenCapLifts(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	// The store's clock runs `behind` real time; the test moves it.
	var behind atomic.Int64
	st.SetClock(func() time.Time { return time.Now().Add(-time.Duration(behind.Load())) })
	c, _, _ := newServerWith(t, server.Config{Store: st})
	project(t, c)
	rc := cappedRunner(t, c, "macbook", 1)

	// The runner's one task for the day started almost a day ago.
	const lifts = 1500 * time.Millisecond
	behind.Store(int64(24*time.Hour - lifts))
	addTask(t, c, "yesterday")
	work(t, rc, "yesterday")
	behind.Store(0)

	// A new task arrives while the runner is still capped. No notify comes
	// when the cap lifts, yet the poll should answer then, not at its end.
	addTask(t, c, "today")
	start := time.Now()
	claim, ok, err := rc.NextTask(ctx, 10*time.Second)
	took := time.Since(start)
	if err != nil || !ok || claim.Task.Title != "today" {
		t.Fatalf("poll = %+v, %v, %v", claim.Task, ok, err)
	}
	if took < lifts/2 || took > 5*time.Second {
		t.Fatalf("poll answered after %s; want about %s, when the cap lifts", took, lifts)
	}
}
