package store

import (
	"context"
	"testing"
	"time"

	"jove.run/jove/internal/api"
)

const lease = time.Minute

// fakeClock makes the store's notion of "now" controllable.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func useFakeClock(s *Store) *fakeClock {
	c := &fakeClock{t: time.Now()}
	s.now = c.now
	return c
}

func register(t *testing.T, s *Store, u User, name string, projects ...string) (Runner, string) {
	t.Helper()
	ctx := context.Background()
	if len(projects) == 0 {
		projects = []string{"weekend-hackers/recipe-app"}
	}
	_, token, err := s.RegisterRunner(ctx, u, api.RegisterRunnerRequest{Name: name, Agent: "fake", Projects: projects})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.RunnerByToken(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	return r, token
}

func addTask(t *testing.T, s *Store, u User, title, priority string) api.Task {
	t.Helper()
	task, err := s.CreateTask(context.Background(), u, "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: title, Priority: priority, Spec: "spec of " + title})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func claim(t *testing.T, s *Store, r Runner) (api.Claim, bool) {
	t.Helper()
	c, ok, err := s.ClaimTask(context.Background(), r, lease)
	if err != nil {
		t.Fatal(err)
	}
	return c.Claim, ok
}

func status(t *testing.T, s *Store, u User, number int64) string {
	t.Helper()
	d, err := s.GetTask(context.Background(), u, "weekend-hackers", "recipe-app", number)
	if err != nil {
		t.Fatal(err)
	}
	return d.Status
}

func TestRegisterRunner(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)

	reg, token, err := s.RegisterRunner(ctx, aisha, api.RegisterRunnerRequest{Name: "macbook", Agent: "fake", Projects: []string{"weekend-hackers/recipe-app"}})
	if err != nil {
		t.Fatal(err)
	}
	if reg.Name != "aisha/macbook" || reg.Agent != "fake" || len(reg.Projects) != 1 || !reg.Online || len(token) < 40 {
		t.Fatalf("registered %+v with token %q", reg, token)
	}
	if r, err := s.RunnerByToken(ctx, token); err != nil || r.Ref != "aisha/macbook" {
		t.Fatalf("RunnerByToken = %+v, %v", r, err)
	}
	_, err = s.RunnerByToken(ctx, "jr_nope")
	wantKind(t, err, ErrUnauthorized)
	_, err = s.RunnerByToken(ctx, "")
	wantKind(t, err, ErrUnauthorized)

	// Registering the same name again replaces the token.
	_, token2, err := s.RegisterRunner(ctx, aisha, api.RegisterRunnerRequest{Name: "macbook", Agent: "fake", Projects: []string{"weekend-hackers/recipe-app"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.RunnerByToken(ctx, token)
	wantKind(t, err, ErrUnauthorized)
	if _, err := s.RunnerByToken(ctx, token2); err != nil {
		t.Fatal(err)
	}

	for _, bad := range []api.RegisterRunnerRequest{
		{Name: "Bad Name", Agent: "fake", Projects: []string{"weekend-hackers/recipe-app"}},
		{Name: "ok", Agent: "", Projects: []string{"weekend-hackers/recipe-app"}},
		{Name: "ok", Agent: "fake"},
		{Name: "ok", Agent: "fake", Projects: []string{"no-slash"}},
	} {
		_, _, err := s.RegisterRunner(ctx, aisha, bad)
		wantKind(t, err, ErrInvalid)
	}

	ben, chen := user(t, s, "ben"), user(t, s, "chen")
	_, _, err = s.RegisterRunner(ctx, ben, api.RegisterRunnerRequest{Name: "pc", Agent: "fake", Projects: []string{"weekend-hackers/recipe-app"}})
	wantKind(t, err, ErrNotFound) // not a member
	join(t, s, "weekend-hackers", chen, api.RoleRequester)
	_, _, err = s.RegisterRunner(ctx, chen, api.RegisterRunnerRequest{Name: "pc", Agent: "fake", Projects: []string{"weekend-hackers/recipe-app"}})
	wantKind(t, err, ErrForbidden) // requesters don't run tasks
}

func TestClaimOrder(t *testing.T) {
	s, aisha := setup(t)
	r, _ := register(t, s, aisha, "macbook")
	addTask(t, s, aisha, "low", api.PriorityLow)
	addTask(t, s, aisha, "first normal", "")
	addTask(t, s, aisha, "high", api.PriorityHigh)
	addTask(t, s, aisha, "second normal", "")

	var got []string
	for {
		c, ok := claim(t, s, r)
		if !ok {
			break
		}
		got = append(got, c.Task.Title)
		if c.Attempt != 1 || c.Task.Spec != "spec of "+c.Task.Title || c.Task.Status != api.StatusRunning ||
			c.Task.Runner != "aisha/macbook" || c.LeaseMS != lease.Milliseconds() || c.HeartbeatEveryMS != (lease/3).Milliseconds() {
			t.Fatalf("claim = %+v", c)
		}
	}
	want := []string{"high", "first normal", "second normal", "low"}
	if len(got) != len(want) {
		t.Fatalf("claimed %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("claimed %v, want %v", got, want)
		}
	}
}

func TestClaimOnlyWhereAllowed(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	if _, err := s.CreateProject(ctx, aisha, api.CreateProjectRequest{Owner: "weekend-hackers", Name: "other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTask(ctx, aisha, "weekend-hackers", "other", api.CreateTaskRequest{Title: "elsewhere"}); err != nil {
		t.Fatal(err)
	}
	ben := user(t, s, "ben")
	join(t, s, "weekend-hackers", ben, api.RoleContributor)
	r, _ := register(t, s, ben, "pc") // serves recipe-app only

	if _, ok := claim(t, s, r); ok {
		t.Fatal("claimed a task from a project the runner doesn't serve")
	}
	addTask(t, s, aisha, "here", "")
	if _, err := s.db.Exec(`DELETE FROM memberships WHERE user_id = ?`, ben.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := claim(t, s, r); ok {
		t.Fatal("ben left the group but his runner still got its task")
	}
}

func TestFinishingAttempts(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	r, _ := register(t, s, aisha, "macbook")
	other, _ := register(t, s, aisha, "desktop")
	for _, title := range []string{"one", "two", "three", "four"} {
		addTask(t, s, aisha, title, "")
	}

	c1, _ := claim(t, s, r)
	_, err := s.Heartbeat(ctx, other, c1.AttemptID, lease)
	wantKind(t, err, ErrNotFound) // not other's attempt
	if _, err := s.Heartbeat(ctx, r, c1.AttemptID, lease); err != nil {
		t.Fatal(err)
	}
	done, err := s.CompleteAttempt(ctx, r, c1.AttemptID, api.CompleteRequest{Summary: "did it"})
	if err != nil || done.Status != api.StatusDone || done.Runner != "" {
		t.Fatalf("complete = %+v, %v", done, err)
	}
	_, err = s.Heartbeat(ctx, r, c1.AttemptID, lease)
	wantKind(t, err, ErrLeaseLost)

	c2, _ := claim(t, s, r)
	review, err := s.CompleteAttempt(ctx, r, c2.AttemptID, api.CompleteRequest{PRURL: "https://github.com/x/y/pull/1"})
	if err != nil || review.Status != api.StatusReview {
		t.Fatalf("complete with PR = %+v, %v", review, err)
	}

	c3, _ := claim(t, s, r)
	failed, err := s.FailAttempt(ctx, r, c3.AttemptID, api.FailRequest{Error: "tests failed"})
	if err != nil || failed.Status != api.StatusFailed {
		t.Fatalf("fail = %+v, %v", failed, err)
	}

	c4, _ := claim(t, s, r)
	released, err := s.ReleaseAttempt(ctx, r, c4.AttemptID, api.ReleaseRequest{Reason: "shutting down"})
	if err != nil || released.Status != api.StatusQueued {
		t.Fatalf("release = %+v, %v", released, err)
	}
	again, ok := claim(t, s, other)
	if !ok || again.Task.Number != c4.Task.Number || again.Attempt != 2 {
		t.Fatalf("reclaim = %+v, %v", again, ok)
	}

	d, _ := s.GetTask(ctx, aisha, "weekend-hackers", "recipe-app", c4.Task.Number)
	if len(d.AttemptLog) != 2 || d.AttemptLog[0].Outcome != api.OutcomeReleased || d.AttemptLog[0].Runner != "aisha/macbook" ||
		d.AttemptLog[0].Error != "shutting down" || d.AttemptLog[1].Outcome != api.OutcomeRunning {
		t.Fatalf("attempts = %+v", d.AttemptLog)
	}
	var kinds []string
	for _, e := range d.History {
		kinds = append(kinds, e.Runner+":"+e.Kind)
	}
	want := "[:task.created aisha/macbook:task.claimed aisha/macbook:task.released aisha/desktop:task.claimed]"
	if got := fmtSlice(kinds); got != want {
		t.Fatalf("history = %s, want %s", got, want)
	}
}

func TestCancelWhileRunning(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	r, _ := register(t, s, aisha, "macbook")
	addTask(t, s, aisha, "doomed", "")
	c, _ := claim(t, s, r)

	if _, err := s.CancelTask(ctx, aisha, "weekend-hackers", "recipe-app", c.Task.Number); err != nil {
		t.Fatal(err)
	}
	_, err := s.Heartbeat(ctx, r, c.AttemptID, lease)
	wantKind(t, err, ErrTaskCanceled)
	_, err = s.CompleteAttempt(ctx, r, c.AttemptID, api.CompleteRequest{})
	wantKind(t, err, ErrTaskCanceled)
	if got := status(t, s, aisha, c.Task.Number); got != api.StatusCanceled {
		t.Fatalf("status = %s", got)
	}
}

func TestExpireLeases(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	clock := useFakeClock(s)
	r, _ := register(t, s, aisha, "macbook")
	task := addTask(t, s, aisha, "flaky machine", "")

	expireOnce := func() int {
		t.Helper()
		if _, ok := claim(t, s, r); !ok {
			t.Fatal("nothing to claim")
		}
		clock.advance(lease / 2)
		if n, _ := s.ExpireLeases(ctx, 3); n != 0 {
			t.Fatal("expired a lease early")
		}
		clock.advance(lease)
		n, err := s.ExpireLeases(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	if n := expireOnce(); n != 1 || status(t, s, aisha, task.Number) != api.StatusQueued {
		t.Fatalf("first expiry: requeued %d, status %s", n, status(t, s, aisha, task.Number))
	}
	expireOnce()
	if n := expireOnce(); n != 0 || status(t, s, aisha, task.Number) != api.StatusFailed {
		t.Fatalf("third expiry: requeued %d, status %s", n, status(t, s, aisha, task.Number))
	}

	// Heartbeats keep a lease alive.
	if _, err := s.RetryTask(ctx, aisha, "weekend-hackers", "recipe-app", task.Number); err != nil {
		t.Fatal(err)
	}
	c, _ := claim(t, s, r)
	for i := 0; i < 5; i++ {
		clock.advance(lease / 2)
		if _, err := s.Heartbeat(ctx, r, c.AttemptID, lease); err != nil {
			t.Fatal(err)
		}
		if n, _ := s.ExpireLeases(ctx, 3); n != 0 {
			t.Fatal("expired a lease that was heartbeating")
		}
	}

	// Retrying reset the count, so one more expiry requeues instead of failing.
	clock.advance(2 * lease)
	if n, _ := s.ExpireLeases(ctx, 3); n != 1 {
		t.Fatalf("after retry: requeued %d", n)
	}
	d, _ := s.GetTask(ctx, aisha, "weekend-hackers", "recipe-app", task.Number)
	if d.Attempts != 4 || d.History[len(d.History)-1].Kind != "task.expired" || d.History[len(d.History)-1].Actor != "" {
		t.Fatalf("task = %+v", d)
	}
}

func TestReregisteringRequeuesHeldTask(t *testing.T) {
	s, aisha := setup(t)
	r, _ := register(t, s, aisha, "macbook")
	task := addTask(t, s, aisha, "interrupted", "")
	claim(t, s, r)

	register(t, s, aisha, "macbook") // the runner restarted
	if got := status(t, s, aisha, task.Number); got != api.StatusQueued {
		t.Fatalf("status = %s", got)
	}
}

func TestRetryTask(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	task := addTask(t, s, aisha, "x", "")
	_, err := s.RetryTask(ctx, aisha, "weekend-hackers", "recipe-app", task.Number)
	wantKind(t, err, ErrConflict) // still queued
	if _, err := s.CancelTask(ctx, aisha, "weekend-hackers", "recipe-app", task.Number); err != nil {
		t.Fatal(err)
	}
	ben := user(t, s, "ben")
	join(t, s, "weekend-hackers", ben, api.RoleMember)
	_, err = s.RetryTask(ctx, ben, "weekend-hackers", "recipe-app", task.Number)
	wantKind(t, err, ErrForbidden)
	if r, err := s.RetryTask(ctx, aisha, "weekend-hackers", "recipe-app", task.Number); err != nil || r.Status != api.StatusQueued {
		t.Fatalf("retry = %+v, %v", r, err)
	}
}

func TestListingRunners(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	clock := useFakeClock(s)
	ben := user(t, s, "ben")
	join(t, s, "weekend-hackers", ben, api.RoleContributor)
	if _, err := s.CreateGroup(ctx, ben, api.CreateGroupRequest{Handle: "bens-secret"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, ben, api.CreateProjectRequest{Owner: "bens-secret", Name: "plans"}); err != nil {
		t.Fatal(err)
	}
	r, _ := register(t, s, aisha, "macbook")
	register(t, s, ben, "pc", "weekend-hackers/recipe-app", "bens-secret/plans")
	task := addTask(t, s, aisha, "x", "")
	claim(t, s, r)

	mine, err := s.ListRunners(ctx, aisha)
	if err != nil || len(mine) != 1 || mine[0].Current != "weekend-hackers/recipe-app#1" || !mine[0].Online {
		t.Fatalf("ListRunners = %+v, %v", mine, err)
	}
	bens, _ := s.ListRunners(ctx, ben)
	if len(bens) != 1 || len(bens[0].Projects) != 2 {
		t.Fatalf("ben's runners = %+v", bens)
	}

	pool, err := s.ProjectRunners(ctx, aisha, "weekend-hackers", "recipe-app")
	if err != nil || len(pool) != 2 {
		t.Fatalf("ProjectRunners = %+v, %v", pool, err)
	}
	for _, p := range pool {
		if p.Projects != nil {
			t.Fatalf("ProjectRunners leaks %s's other projects: %v", p.Name, p.Projects)
		}
	}

	clock.advance(2 * defaultOnlineWindow)
	if mine, _ := s.ListRunners(ctx, aisha); mine[0].Online {
		t.Fatal("runner silent for 90s still online")
	}
	// An open poll keeps a quiet runner online.
	if err := s.RunnerPolling(ctx, r, true); err != nil {
		t.Fatal(err)
	}
	clock.advance(10 * defaultOnlineWindow)
	if mine, _ := s.ListRunners(ctx, aisha); !mine[0].Online {
		t.Fatal("runner with an open poll shown offline")
	}
	if err := s.RunnerPolling(ctx, r, false); err != nil {
		t.Fatal(err)
	}
	clock.advance(2 * defaultOnlineWindow)
	if mine, _ := s.ListRunners(ctx, aisha); mine[0].Online {
		t.Fatal("runner whose poll closed 90s ago still online")
	}
	if err := s.RunnerPolling(ctx, r, true); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearPolling(ctx); err != nil {
		t.Fatal(err)
	}
	clock.advance(2 * defaultOnlineWindow)
	if mine, _ := s.ListRunners(ctx, aisha); mine[0].Online {
		t.Fatal("ClearPolling didn't forget the open poll")
	}
	_ = task
	outsider := user(t, s, "eve")
	_, err = s.ProjectRunners(ctx, outsider, "weekend-hackers", "recipe-app")
	wantKind(t, err, ErrNotFound)
}

func fmtSlice(s []string) string {
	out := "["
	for i, v := range s {
		if i > 0 {
			out += " "
		}
		out += v
	}
	return out + "]"
}
