package store

import (
	"context"
	"testing"
	"time"

	"jove.run/jove/internal/api"
)

func TestInsights(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	clock := useFakeClock(s)
	clock.t = time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC)
	if _, err := s.CreateProject(ctx, aisha, api.CreateProjectRequest{Owner: "weekend-hackers", Name: "other"}); err != nil {
		t.Fatal(err)
	}
	ben := user(t, s, "ben")
	join(t, s, "weekend-hackers", ben, api.RoleMember)
	mac, _ := register(t, s, aisha, "macbook")
	pc, _ := register(t, s, ben, "pc")

	// Two days ago: ben's runner finishes a task in 10 minutes.
	clock.t = clock.t.Add(-48 * time.Hour)
	t1 := addTask(t, s, aisha, "one", "")
	clock.advance(5 * time.Minute)
	c1, _ := claim(t, s, pc)
	clock.advance(10 * time.Minute)
	if _, err := s.CompleteAttempt(ctx, pc, c1.AttemptID, api.CompleteRequest{}); err != nil {
		t.Fatal(err)
	}

	// Today: ben asks for two tasks; aisha's runner fails one, ben's
	// finishes the other in 20 minutes.
	clock.t = clock.t.Add(48*time.Hour - 15*time.Minute)
	if _, err := s.CreateTask(ctx, ben, "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: "two"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTask(ctx, ben, "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: "three"}); err != nil {
		t.Fatal(err)
	}
	c2, _ := claim(t, s, mac)
	if _, err := s.FailAttempt(ctx, mac, c2.AttemptID, api.FailRequest{Error: "no"}); err != nil {
		t.Fatal(err)
	}
	c3, _ := claim(t, s, pc)
	clock.advance(20 * time.Minute)
	if _, err := s.CompleteAttempt(ctx, pc, c3.AttemptID, api.CompleteRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTask(ctx, aisha, "weekend-hackers", "other", api.CreateTaskRequest{Title: "waiting"}); err != nil {
		t.Fatal(err)
	}

	if err := s.RunnerPolling(ctx, pc, true); err != nil { // ben's runner is waiting for work
		t.Fatal(err)
	}
	in, err := s.Insights(ctx, aisha, "weekend-hackers", "", 7, 0)
	if err != nil {
		t.Fatal(err)
	}
	tot := in.Totals
	if tot.Created != 4 || tot.Claimed != 3 || tot.Completed != 2 || tot.Failed != 1 || tot.OpenNow != 1 {
		t.Fatalf("totals = %+v", tot)
	}
	if tot.AvgCompletionMS != (15 * time.Minute).Milliseconds() {
		t.Fatalf("avg completion = %v", time.Duration(tot.AvgCompletionMS)*time.Millisecond)
	}
	if tot.AgentTimeMS != (30 * time.Minute).Milliseconds() {
		t.Fatalf("agent time = %v", time.Duration(tot.AgentTimeMS)*time.Millisecond)
	}
	if tot.Runners != 2 || tot.RunnersOnline != 1 {
		t.Fatalf("runners = %d/%d", tot.RunnersOnline, tot.Runners)
	}

	if len(in.People) != 2 || in.People[0].Handle != "ben" || in.People[0].Completed != 2 || in.People[0].Requested != 2 ||
		in.People[1].Handle != "aisha" || in.People[1].Failed != 1 || in.People[1].Requested != 2 {
		t.Fatalf("people = %+v", in.People)
	}
	if len(in.Runners) != 2 || in.Runners[0].Name != "ben/pc" || in.Runners[0].Completed != 2 || !in.Runners[0].Online || in.Runners[1].Online {
		t.Fatalf("runners = %+v", in.Runners)
	}
	if len(in.Daily) != 7 || in.Daily[6].Day != "2026-12-10" || in.Daily[6].Completed != 1 || in.Daily[6].Failed != 1 ||
		in.Daily[6].Created != 3 || in.Daily[4].Day != "2026-12-08" || in.Daily[4].Completed != 1 {
		t.Fatalf("daily = %+v", in.Daily)
	}
	if len(in.Projects) != 2 || in.Projects[0].Project != "weekend-hackers/other" || in.Projects[0].Open != 1 ||
		in.Projects[1].Completed != 2 {
		t.Fatalf("projects = %+v", in.Projects)
	}

	// One project, a shorter range: only today.
	one, err := s.Insights(ctx, aisha, "weekend-hackers", "recipe-app", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if one.Totals.Completed != 1 || one.Totals.Created != 2 || len(one.Projects) != 1 || len(one.Daily) != 1 {
		t.Fatalf("one project today = %+v", one.Totals)
	}

	// Time zones move work between days: 14:40 UTC on Dec 10 is Dec 11 at UTC+10.
	east, _ := s.Insights(ctx, aisha, "weekend-hackers", "", 7, 10*60)
	if east.Daily[6].Day != "2026-12-11" || east.Daily[6].Completed != 1 {
		t.Fatalf("UTC+10 daily = %+v", east.Daily[5:])
	}
	if t1.Number != 1 {
		t.Fatalf("first task is #%d", t1.Number)
	}

	// Outsiders see nothing.
	eve := user(t, s, "eve")
	_, err = s.Insights(ctx, eve, "weekend-hackers", "", 7, 0)
	wantKind(t, err, ErrNotFound)
}
