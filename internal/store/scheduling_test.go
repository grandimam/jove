package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"jove.run/jove/internal/api"
)

// registerWith registers a runner for recipe-app with the given settings.
func registerWith(t *testing.T, s *Store, u User, req api.RegisterRunnerRequest) Runner {
	t.Helper()
	ctx := context.Background()
	req.Agent = "fake"
	if req.Projects == nil {
		req.Projects = []string{"weekend-hackers/recipe-app"}
	}
	_, token, err := s.RegisterRunner(ctx, u, req)
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.RunnerByToken(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// take claims and completes up to n tasks (all it can get, if n < 0) and
// returns their titles.
func take(t *testing.T, s *Store, r Runner, n int) []string {
	t.Helper()
	got := []string{}
	for n < 0 || len(got) < n {
		c, ok := claim(t, s, r)
		if !ok {
			break
		}
		got = append(got, c.Task.Title)
		if _, err := s.CompleteAttempt(context.Background(), r, c.AttemptID, api.CompleteRequest{}); err != nil {
			t.Fatal(err)
		}
	}
	return got
}

func wantTitles(t *testing.T, got []string, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("claimed %v, want %v", got, want)
	}
}

// oneRunner returns a check that a runner listing holds exactly one runner:
// oneRunner(t)(s.ListRunners(ctx, u)).
func oneRunner(t *testing.T) func([]api.Runner, error) api.Runner {
	return func(runners []api.Runner, err error) api.Runner {
		t.Helper()
		if err != nil || len(runners) != 1 {
			t.Fatalf("runners = %+v, %v", runners, err)
		}
		return runners[0]
	}
}

func TestRequestersTakeTurns(t *testing.T) {
	s, aisha := setup(t)
	ben, chen := user(t, s, "ben"), user(t, s, "chen")
	join(t, s, "weekend-hackers", ben, api.RoleMember)
	join(t, s, "weekend-hackers", chen, api.RoleMember)
	r, _ := register(t, s, aisha, "macbook")

	addTask(t, s, ben, "b-low", api.PriorityLow) // oldest of all, but low priority
	for _, title := range []string{"a1", "a2", "a3", "a4"} {
		addTask(t, s, aisha, title, "")
	}
	addTask(t, s, ben, "b1", "")
	addTask(t, s, ben, "b2", "")
	addTask(t, s, chen, "c1", "")
	addTask(t, s, chen, "c-high", api.PriorityHigh) // newest of all, but high priority

	// High priority first. Then, among normal tasks, whoever was served least
	// recently: neither aisha nor ben has been (aisha's task is older), chen
	// has (c-high). After that it goes round the table, each person's oldest
	// task first, and aisha's leftovers run once nobody else is waiting.
	wantTitles(t, take(t, s, r, -1), "c-high", "a1", "b1", "c1", "a2", "b2", "a3", "a4", "b-low")
}

func TestTurnsFollowTheLastClaim(t *testing.T) {
	s, aisha := setup(t)
	ben := user(t, s, "ben")
	join(t, s, "weekend-hackers", ben, api.RoleMember)
	r, _ := register(t, s, aisha, "macbook")

	addTask(t, s, ben, "b1", "")
	wantTitles(t, take(t, s, r, 1), "b1")
	for _, title := range []string{"a1", "a2", "a3"} {
		addTask(t, s, aisha, title, "")
	}
	wantTitles(t, take(t, s, r, 1), "a1")
	// ben's new task goes ahead of aisha's older ones: his last turn (b1)
	// came before hers (a1).
	addTask(t, s, ben, "b2", "")
	wantTitles(t, take(t, s, r, -1), "b2", "a2", "a3")
}

func TestDailyTaskCap(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	clock := useFakeClock(s)
	clock.t = clock.t.Truncate(time.Millisecond)
	start := clock.t
	r := registerWith(t, s, aisha, api.RegisterRunnerRequest{Name: "macbook", MaxTasksPerDay: 2})
	for _, title := range []string{"one", "two", "three", "four"} {
		addTask(t, s, aisha, title, "")
	}

	wantTitles(t, take(t, s, r, 1), "one")
	clock.advance(time.Hour)
	// The second task reaches the cap, and the third has to wait until the
	// first claim is a day old.
	wantTitles(t, take(t, s, r, -1), "two")
	wantResting(t, s, r, aisha, start.Add(24*time.Hour), api.CapTasks)

	clock.advance(23*time.Hour - time.Millisecond)
	wantTitles(t, take(t, s, r, -1))
	clock.advance(time.Millisecond)
	wantTitles(t, take(t, s, r, -1), "three")
	// The window rolls: now the second claim is the one to age out.
	wantResting(t, s, r, aisha, start.Add(25*time.Hour), api.CapTasks)
	clock.advance(time.Hour)
	if rest, err := s.RestingFor(ctx, r); err != nil || rest != 0 {
		t.Fatalf("RestingFor after the window rolled = %s, %v", rest, err)
	}
	wantTitles(t, take(t, s, r, -1), "four")
}

func TestDailyAgentTimeCap(t *testing.T) {
	s, aisha := setup(t)
	clock := useFakeClock(s)
	clock.t = clock.t.Truncate(time.Millisecond)
	start := clock.t
	r := registerWith(t, s, aisha, api.RegisterRunnerRequest{Name: "macbook", MaxAgentMinutesPerDay: 60})
	for _, title := range []string{"one", "two", "three"} {
		addTask(t, s, aisha, title, "")
	}

	work := func(title string, d time.Duration) {
		t.Helper()
		c, ok := claim(t, s, r)
		if !ok || c.Task.Title != title {
			t.Fatalf("claim = %+v, %v; want %s", c.Task, ok, title)
		}
		clock.advance(d)
		if _, err := s.CompleteAttempt(context.Background(), r, c.AttemptID, api.CompleteRequest{}); err != nil {
			t.Fatal(err)
		}
	}
	work("one", 40*time.Minute)
	work("two", 30*time.Minute) // 40 minutes used: under the cap, so it starts
	// 70 minutes used. Once "one" ages out only 30 remain, so that's when
	// the runner can work again.
	wantTitles(t, take(t, s, r, -1))
	wantResting(t, s, r, aisha, start.Add(24*time.Hour), api.CapAgentTime)
	clock.advance(24*time.Hour - 70*time.Minute - time.Millisecond)
	wantTitles(t, take(t, s, r, -1))
	clock.advance(time.Millisecond)
	wantTitles(t, take(t, s, r, -1), "three")
}

// wantResting checks that r is at a cap until the given time, as the store
// and its owner's runner list report it.
func wantResting(t *testing.T, s *Store, r Runner, owner User, until time.Time, by string) {
	t.Helper()
	ctx := context.Background()
	rest, err := s.RestingFor(ctx, r)
	if err != nil || rest != until.Sub(s.now()) {
		t.Fatalf("RestingFor = %s, %v; want %s", rest, err, until.Sub(s.now()))
	}
	got := oneRunner(t)(s.ListRunners(ctx, owner))
	if got.CappedUntil == nil || !got.CappedUntil.Equal(until) || got.CappedBy != by {
		t.Fatalf("runner = capped until %v by %q; want %v by %q", got.CappedUntil, got.CappedBy, until, by)
	}
}

func TestRunnerTags(t *testing.T) {
	no := false
	for _, tc := range []struct {
		name    string
		tags    []string
		include *bool
		want    []string
	}{
		{"no tags take anything", nil, nil, []string{"plain", "fe", "go", "both"}},
		{"tags also take untagged by default", []string{"frontend"}, nil, []string{"plain", "fe", "both"}},
		{"tags without untagged", []string{"frontend"}, &no, []string{"fe", "both"}},
		{"tags are normalized", []string{" Go ", "docs"}, nil, []string{"plain", "go", "both"}},
		{"no match", []string{"docs"}, &no, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			s, aisha := setup(t)
			for _, task := range []struct {
				title string
				tags  []string
			}{{"plain", nil}, {"fe", []string{"frontend"}}, {"go", []string{"go"}}, {"both", []string{"go", "frontend"}}} {
				if _, err := s.CreateTask(ctx, aisha, "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: task.title, Tags: task.tags}); err != nil {
					t.Fatal(err)
				}
			}
			r := registerWith(t, s, aisha, api.RegisterRunnerRequest{Name: "macbook", Tags: tc.tags, IncludeUntagged: tc.include})
			wantTitles(t, take(t, s, r, -1), tc.want...)
		})
	}
}

func TestRunnerSettingsAndWhoSeesThem(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	ben := user(t, s, "ben")
	join(t, s, "weekend-hackers", ben, api.RoleContributor)
	no := false
	r := registerWith(t, s, ben, api.RegisterRunnerRequest{Name: "pc", Tags: []string{"frontend"}, IncludeUntagged: &no,
		MaxTasksPerDay: 1, MaxAgentMinutesPerDay: 90})

	mine := oneRunner(t)(s.ListRunners(ctx, ben))
	if !slices.Equal(mine.Tags, []string{"frontend"}) || mine.IncludeUntagged || mine.MaxTasksPerDay != 1 ||
		mine.MaxAgentMinutesPerDay != 90 || mine.CappedUntil != nil {
		t.Fatalf("ben's view of his runner = %+v", mine)
	}
	if own := oneRunner(t)(s.ProjectRunners(ctx, ben, "weekend-hackers", "recipe-app")); own.MaxTasksPerDay != 1 {
		t.Fatalf("ben's runner in the project list hides his own caps: %+v", own)
	}
	// Others see what the runner takes, but not its owner's caps.
	theirs := oneRunner(t)(s.ProjectRunners(ctx, aisha, "weekend-hackers", "recipe-app"))
	if !slices.Equal(theirs.Tags, []string{"frontend"}) || theirs.IncludeUntagged || theirs.MaxTasksPerDay != 0 || theirs.MaxAgentMinutesPerDay != 0 {
		t.Fatalf("aisha's view of ben's runner = %+v", theirs)
	}

	// Everyone sees that it's resting, and until when.
	if _, err := s.CreateTask(ctx, aisha, "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: "css", Tags: []string{"frontend"}}); err != nil {
		t.Fatal(err)
	}
	take(t, s, r, 1)
	theirs = oneRunner(t)(s.ProjectRunners(ctx, aisha, "weekend-hackers", "recipe-app"))
	if theirs.CappedUntil == nil || theirs.CappedBy != api.CapTasks {
		t.Fatalf("aisha doesn't see that ben's runner is resting: %+v", theirs)
	}

	// Registering again replaces the settings.
	registerWith(t, s, ben, api.RegisterRunnerRequest{Name: "pc"})
	mine = oneRunner(t)(s.ListRunners(ctx, ben))
	if len(mine.Tags) != 0 || mine.Tags == nil || !mine.IncludeUntagged || mine.MaxTasksPerDay != 0 || mine.CappedUntil != nil {
		t.Fatalf("after re-registering = %+v", mine)
	}

	for _, bad := range []api.RegisterRunnerRequest{
		{MaxTasksPerDay: -1},
		{MaxAgentMinutesPerDay: -5},
		{MaxAgentMinutesPerDay: 24*60 + 1},
		{Tags: []string{"not a tag"}},
		{Tags: []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}},
	} {
		bad.Name, bad.Agent, bad.Projects = "pc", "fake", []string{"weekend-hackers/recipe-app"}
		_, _, err := s.RegisterRunner(ctx, ben, bad)
		wantKind(t, err, ErrInvalid)
	}
}

func TestQueueLimitPerRequester(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	ben := user(t, s, "ben")
	join(t, s, "weekend-hackers", ben, api.RoleMember)
	two, minus := 2, -1
	_, err := s.UpdateGroup(ctx, ben, "weekend-hackers", api.UpdateGroupRequest{MaxQueuedPerRequester: &two})
	wantKind(t, err, ErrForbidden)
	_, err = s.UpdateGroup(ctx, aisha, "weekend-hackers", api.UpdateGroupRequest{MaxQueuedPerRequester: &minus})
	wantKind(t, err, ErrInvalid)
	g, err := s.UpdateGroup(ctx, aisha, "weekend-hackers", api.UpdateGroupRequest{MaxQueuedPerRequester: &two})
	if err != nil || g.MaxQueuedPerRequester != 2 {
		t.Fatalf("UpdateGroup = %+v, %v", g, err)
	}

	addBen := func(title string) error {
		_, err := s.CreateTask(ctx, ben, "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: title})
		return err
	}
	if addBen("b1") != nil || addBen("b2") != nil {
		t.Fatal("ben couldn't queue two tasks")
	}
	wantKind(t, addBen("b3"), ErrConflict)
	addTask(t, s, aisha, "a1", "") // the limit is per person
	addTask(t, s, aisha, "a2", "")

	// Once one of his tasks starts, ben can queue another.
	r, _ := register(t, s, aisha, "macbook")
	if got := take(t, s, r, 1); got[0] != "b1" {
		t.Fatalf("claimed %v", got)
	}
	if err := addBen("b3"); err != nil {
		t.Fatal(err)
	}
	// Retrying counts too: it queues the task again.
	if _, err := s.CancelTask(ctx, ben, "weekend-hackers", "recipe-app", 2); err != nil { // b2
		t.Fatal(err)
	}
	if err := addBen("b4"); err != nil {
		t.Fatal(err)
	}
	_, err = s.RetryTask(ctx, aisha, "weekend-hackers", "recipe-app", 2)
	wantKind(t, err, ErrConflict)

	if lists, _ := s.ListGroups(ctx, aisha); lists[0].MaxQueuedPerRequester != 2 {
		t.Fatalf("ListGroups = %+v", lists[0])
	}
	zero := 0
	if _, err := s.UpdateGroup(ctx, aisha, "weekend-hackers", api.UpdateGroupRequest{MaxQueuedPerRequester: &zero}); err != nil {
		t.Fatal(err)
	}
	if err := addBen("b5"); err != nil {
		t.Fatalf("with the limit off: %v", err)
	}
}
