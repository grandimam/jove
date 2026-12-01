package cli

import (
	"encoding/json"
	"testing"
	"time"

	"jove.run/jove/internal/api"
)

func TestRunnerListShowsResting(t *testing.T) {
	c := newCLI(t)
	c.ok("group", "create", "weekend")
	c.ok("project", "create", "weekend/app")
	c.ok("task", "add", "One", "-p", "weekend/app")
	c.ok("task", "add", "Two", "-p", "weekend/app")

	// One task a day: after the first, the runner rests for 24 hours.
	c.ok("runner", "start", "--name", "laptop", "-p", "weekend/app", "--fake-duration", "10ms", "--max-tasks", "1", "--max-tasks-per-day", "1")
	contains(t, c.ok("runner", "list"), "dev/laptop", "● resting until ", "(daily task cap)")

	var runners []api.Runner
	if err := json.Unmarshal([]byte(c.ok("--json", "runner", "list")), &runners); err != nil {
		t.Fatal(err)
	}
	if len(runners) != 1 || runners[0].CappedUntil == nil || runners[0].CappedBy != api.CapTasks {
		t.Fatalf("--json runner list = %+v", runners)
	}
}

func TestRunnerStatus(t *testing.T) {
	// Local times, so the labels don't depend on the machine's time zone.
	now := time.Date(2026, 12, 1, 9, 30, 0, 0, time.Local)
	at := func(day, hour int) *time.Time {
		t := time.Date(2026, 12, day, hour, 0, 0, 0, time.Local)
		return &t
	}
	seen := time.Now().Add(-10 * time.Minute) // ago() reads the clock
	for _, tc := range []struct {
		r    api.Runner
		want string
	}{
		{api.Runner{Online: true}, "● idle"},
		{api.Runner{Online: true, Current: "g/p#3"}, "● busy"},
		{api.Runner{Online: true, CappedUntil: at(1, 14), CappedBy: api.CapTasks}, "● resting until 14:00 (daily task cap)"},
		{api.Runner{Online: true, CappedUntil: at(2, 8), CappedBy: api.CapAgentTime}, "● resting until Dec 2 08:00 (daily agent time cap)"},
		{api.Runner{Online: true, CappedUntil: at(1, 9), CappedBy: api.CapTasks}, "● idle"},                    // the cap has lifted
		{api.Runner{Online: true, Current: "g/p#3", CappedUntil: at(1, 14), CappedBy: api.CapTasks}, "● busy"}, // finishing the task that reached it
		{api.Runner{LastSeenAt: &seen, CappedUntil: at(1, 14), CappedBy: api.CapTasks}, "○ offline, seen 10m ago"},
	} {
		if got := runnerStatus(tc.r, now); got != tc.want {
			t.Errorf("runnerStatus(%+v) = %q, want %q", tc.r, got, tc.want)
		}
	}
}
