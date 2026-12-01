package store

import (
	"context"
	"strings"
	"testing"

	"jove.run/jove/internal/api"
)

const (
	group = "weekend-hackers"
	proj  = "recipe-app"
)

// toReview has the runner claim the next task and finish it with a pull
// request, so the task waits for review.
func toReview(t *testing.T, s *Store, r Runner) api.Claim {
	t.Helper()
	c, ok := claim(t, s, r)
	if !ok {
		t.Fatal("nothing to claim")
	}
	if _, err := s.CompleteAttempt(context.Background(), r, c.AttemptID, api.CompleteRequest{PRURL: "https://github.com/x/y/pull/1"}); err != nil {
		t.Fatal(err)
	}
	return c
}

func comment(t *testing.T, s *Store, u User, number int64, body string) api.TaskComment {
	t.Helper()
	c, err := s.AddComment(context.Background(), u, group, proj, number, api.CommentRequest{Body: body})
	if err != nil {
		t.Fatalf("%s commenting: %v", u.Handle, err)
	}
	return c
}

func taskDetail(t *testing.T, s *Store, u User, number int64) api.TaskDetail {
	t.Helper()
	d, err := s.GetTask(context.Background(), u, group, proj, number)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func historyKinds(d api.TaskDetail) string {
	var kinds []string
	for _, e := range d.History {
		kinds = append(kinds, e.Actor+":"+e.Kind)
	}
	return strings.Join(kinds, " ")
}

func bodies(cs []api.TaskComment) string {
	var b []string
	for _, c := range cs {
		b = append(b, c.Kind+":"+c.Body)
	}
	return strings.Join(b, " | ")
}

func TestCommentPermissions(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	ben, chen, dana, ravi, eve := user(t, s, "ben"), user(t, s, "chen"), user(t, s, "dana"), user(t, s, "ravi"), user(t, s, "eve")
	join(t, s, group, ben, api.RoleMember)
	join(t, s, group, chen, api.RoleContributor)
	join(t, s, group, dana, api.RoleMaintainer)
	join(t, s, group, ravi, api.RoleRequester)
	anon := User{}

	task := addTask(t, s, aisha, "one", "")
	ravis, err := s.CreateTask(ctx, ravi, group, proj, api.CreateTaskRequest{Title: "ravi's"})
	if err != nil {
		t.Fatal(err)
	}

	// Members who can add tasks comment; contributors don't.
	for _, u := range []User{aisha, ben, dana, ravi} {
		comment(t, s, u, task.Number, "hi from "+u.Handle)
	}
	_, err = s.AddComment(ctx, chen, group, proj, task.Number, api.CommentRequest{Body: "me too"})
	wantKind(t, err, ErrForbidden)

	// The task's creator may comment on it even after losing the right to
	// add tasks, but not on anyone else's.
	if _, err := s.db.Exec(`UPDATE memberships SET role = 'contributor' WHERE user_id = ?`, ravi.ID); err != nil {
		t.Fatal(err)
	}
	comment(t, s, ravi, ravis.Number, "still mine")
	_, err = s.AddComment(ctx, ravi, group, proj, task.Number, api.CommentRequest{Body: "not mine"})
	wantKind(t, err, ErrForbidden)

	// Outsiders can't see a private group's comments, let alone add one.
	_, err = s.GetTask(ctx, eve, group, proj, task.Number)
	wantKind(t, err, ErrNotFound)
	_, err = s.AddComment(ctx, eve, group, proj, task.Number, api.CommentRequest{Body: "hello?"})
	wantKind(t, err, ErrNotFound)

	// Bodies are trimmed, required and limited.
	_, err = s.AddComment(ctx, ben, group, proj, task.Number, api.CommentRequest{Body: "  \n "})
	wantKind(t, err, ErrInvalid)
	_, err = s.AddComment(ctx, ben, group, proj, task.Number, api.CommentRequest{Body: strings.Repeat("é", api.MaxCommentLen+1)})
	wantKind(t, err, ErrInvalid)
	if c := comment(t, s, ben, task.Number, strings.Repeat("é", api.MaxCommentLen)); len([]rune(c.Body)) != api.MaxCommentLen {
		t.Fatalf("longest comment = %d characters", len([]rune(c.Body)))
	}
	_, err = s.AddComment(ctx, ben, group, proj, 99, api.CommentRequest{Body: "where?"})
	wantKind(t, err, ErrNotFound)

	// A public group's comments are open to everyone, read-only.
	if _, err := s.UpdateGroup(ctx, aisha, group, api.UpdateGroupRequest{Visibility: ptr("public")}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []User{eve, anon} {
		d := taskDetail(t, s, u, task.Number)
		if len(d.Comments) != 5 || d.Comments[0].Author != "aisha" || d.Comments[0].Body != "hi from aisha" || d.Comments[0].Kind != api.CommentNote {
			t.Fatalf("%q sees comments %+v", u.Handle, d.Comments)
		}
		if d.Can != (api.TaskAbilities{}) {
			t.Fatalf("%q can %+v", u.Handle, d.Can)
		}
		_, err := s.AddComment(ctx, u, group, proj, task.Number, api.CommentRequest{Body: "drive-by"})
		wantKind(t, err, ErrForbidden)
	}

	// What each role is told it can do.
	for _, c := range []struct {
		u    User
		want api.TaskAbilities
	}{
		{aisha, api.TaskAbilities{Comment: true, Review: true, Moderate: true}},
		{dana, api.TaskAbilities{Comment: true, Review: true, Moderate: true}},
		{ben, api.TaskAbilities{Comment: true, Review: true}},
		{chen, api.TaskAbilities{}},
		{ravi, api.TaskAbilities{}}, // a contributor now
	} {
		if got := taskDetail(t, s, c.u, task.Number).Can; got != c.want {
			t.Errorf("%s can %+v, want %+v", c.u.Handle, got, c.want)
		}
	}
	if got := taskDetail(t, s, ravi, ravis.Number).Can; got != (api.TaskAbilities{Comment: true}) {
		t.Errorf("ravi on his own task can %+v", got)
	}

	if got, want := historyKinds(taskDetail(t, s, aisha, ravis.Number)), "ravi:task.created ravi:task.commented"; got != want {
		t.Fatalf("history = %s, want %s", got, want)
	}
}

func TestEditAndDeleteComments(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	ben, dana, ravi := user(t, s, "ben"), user(t, s, "dana"), user(t, s, "ravi")
	join(t, s, group, ben, api.RoleMember)
	join(t, s, group, dana, api.RoleMaintainer)
	join(t, s, group, ravi, api.RoleRequester)
	task := addTask(t, s, aisha, "one", "")
	other := addTask(t, s, aisha, "two", "")
	bens := comment(t, s, ben, task.Number, "first draft")

	// Only the author edits, even over an owner.
	for _, u := range []User{aisha, dana, ravi} {
		_, err := s.EditComment(ctx, u, group, proj, task.Number, bens.ID, api.CommentRequest{Body: "rewritten"})
		wantKind(t, err, ErrForbidden)
	}
	edited, err := s.EditComment(ctx, ben, group, proj, task.Number, bens.ID, api.CommentRequest{Body: " second draft "})
	if err != nil || edited.Body != "second draft" || edited.EditedAt == nil || edited.ID != bens.ID || !edited.CreatedAt.Equal(bens.CreatedAt) {
		t.Fatalf("edit = %+v, %v", edited, err)
	}
	if bens.EditedAt != nil {
		t.Fatalf("new comment has edited_at %v", bens.EditedAt)
	}
	_, err = s.EditComment(ctx, ben, group, proj, task.Number, bens.ID, api.CommentRequest{Body: ""})
	wantKind(t, err, ErrInvalid)
	_, err = s.EditComment(ctx, ben, group, proj, other.Number, bens.ID, api.CommentRequest{Body: "wrong task"})
	wantKind(t, err, ErrNotFound)

	// Members and requesters can't delete other people's comments;
	// owners and maintainers can.
	wantKind(t, s.DeleteComment(ctx, ravi, group, proj, task.Number, bens.ID), ErrForbidden)
	if err := s.DeleteComment(ctx, dana, group, proj, task.Number, bens.ID); err != nil {
		t.Fatalf("maintainer delete: %v", err)
	}
	wantKind(t, s.DeleteComment(ctx, dana, group, proj, task.Number, bens.ID), ErrNotFound)
	aishas := comment(t, s, aisha, task.Number, "owner's note")
	wantKind(t, s.DeleteComment(ctx, dana, group, proj, other.Number, aishas.ID), ErrNotFound) // wrong task
	if err := s.DeleteComment(ctx, dana, group, proj, task.Number, aishas.ID); err != nil {
		t.Fatalf("maintainer deletes owner's comment: %v", err)
	}

	// Authors delete their own. Once they can't comment anymore they can
	// still delete what they wrote, but not edit it.
	ravis := comment(t, s, ravi, task.Number, "requester's note")
	ravis2 := comment(t, s, ravi, task.Number, "another")
	if _, err := s.db.Exec(`UPDATE memberships SET role = 'contributor' WHERE user_id = ?`, ravi.ID); err != nil {
		t.Fatal(err)
	}
	_, err = s.EditComment(ctx, ravi, group, proj, task.Number, ravis.ID, api.CommentRequest{Body: "changed"})
	wantKind(t, err, ErrForbidden)
	if err := s.DeleteComment(ctx, ravi, group, proj, task.Number, ravis.ID); err != nil {
		t.Fatalf("author delete: %v", err)
	}

	d := taskDetail(t, s, aisha, task.Number)
	if len(d.Comments) != 1 || d.Comments[0].ID != ravis2.ID {
		t.Fatalf("comments left = %+v", d.Comments)
	}
	want := "aisha:task.created ben:task.commented dana:task.comment_deleted aisha:task.commented dana:task.comment_deleted " +
		"ravi:task.commented ravi:task.commented ravi:task.comment_deleted"
	if got := historyKinds(d); got != want {
		t.Fatalf("history = %s\nwant      %s", got, want)
	}
}

func TestApprove(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	ben, chen := user(t, s, "ben"), user(t, s, "chen")
	join(t, s, group, ben, api.RoleMember)
	join(t, s, group, chen, api.RoleContributor)
	r, _ := register(t, s, aisha, "macbook")
	task := addTask(t, s, aisha, "one", "")

	_, err := s.ApproveTask(ctx, ben, group, proj, task.Number)
	wantKind(t, err, ErrConflict) // still queued
	toReview(t, s, r)

	_, err = s.ApproveTask(ctx, chen, group, proj, task.Number)
	wantKind(t, err, ErrForbidden)
	done, err := s.ApproveTask(ctx, ben, group, proj, task.Number)
	if err != nil || done.Status != api.StatusDone {
		t.Fatalf("approve = %+v, %v", done, err)
	}
	_, err = s.ApproveTask(ctx, ben, group, proj, task.Number)
	wantKind(t, err, ErrConflict)
	if got, want := historyKinds(taskDetail(t, s, aisha, task.Number)), "aisha:task.created aisha:task.claimed aisha:task.completed ben:task.approved"; got != want {
		t.Fatalf("history = %s, want %s", got, want)
	}

	// With a pull request open (or being opened), merging it marks the task
	// done, not approving. Once it's out of play, approving works again.
	addTask(t, s, aisha, "two", "")
	c := toReview(t, s, r)
	d := taskDetail(t, s, ben, c.Task.Number)
	for _, state := range []string{api.PROpening, api.PROpen} {
		d.PR = &api.PullRequest{Number: 7, URL: "https://github.com/x/y/pull/7", State: state}
		_, err = s.approve(ctx, ben, group, proj, d.Task)
		wantKind(t, err, ErrConflict)
		if !strings.Contains(err.Error(), "merge it on GitHub") {
			t.Fatalf("err = %v", err)
		}
	}
	if got := status(t, s, aisha, c.Task.Number); got != api.StatusReview {
		t.Fatalf("status after refused approve = %s", got)
	}
	d.PR.State = api.PRFailed
	if done, err := s.approve(ctx, ben, group, proj, d.Task); err != nil || done.Status != api.StatusDone {
		t.Fatalf("approve with failed PR = %+v, %v", done, err)
	}
}

func TestRequestChangesCarriesFeedbackToTheNextClaim(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	ben, chen := user(t, s, "ben"), user(t, s, "chen")
	join(t, s, group, ben, api.RoleMember)
	join(t, s, group, chen, api.RoleContributor)
	r, _ := register(t, s, aisha, "macbook")
	task := addTask(t, s, aisha, "search", "")

	first := toReview(t, s, r)
	if first.Attempt != 1 || len(first.Feedback) != 0 {
		t.Fatalf("first claim = %+v", first)
	}
	if _, err := s.db.Exec(`UPDATE tasks SET lease_expiries = 2 WHERE id = (SELECT id FROM tasks WHERE number = ?)`, task.Number); err != nil {
		t.Fatal(err)
	}

	_, err := s.RequestChanges(ctx, chen, group, proj, task.Number, api.CommentRequest{Body: "nope"})
	wantKind(t, err, ErrForbidden)
	_, err = s.RequestChanges(ctx, ben, group, proj, task.Number, api.CommentRequest{Body: " "})
	wantKind(t, err, ErrInvalid)

	comment(t, s, aisha, task.Number, "looks close") // a plain comment isn't feedback
	queued, err := s.RequestChanges(ctx, ben, group, proj, task.Number, api.CommentRequest{Body: "Use a trie, not a scan."})
	if err != nil || queued.Status != api.StatusQueued {
		t.Fatalf("request changes = %+v, %v", queued, err)
	}
	var expiries int
	if err := s.db.QueryRow(`SELECT lease_expiries FROM tasks WHERE number = ?`, task.Number).Scan(&expiries); err != nil || expiries != 0 {
		t.Fatalf("lease_expiries = %d, %v", expiries, err)
	}
	_, err = s.RequestChanges(ctx, ben, group, proj, task.Number, api.CommentRequest{Body: "again"})
	wantKind(t, err, ErrConflict) // not in review anymore
	comment(t, s, aisha, task.Number, "also, while it's queued")

	d := taskDetail(t, s, aisha, task.Number)
	cr := d.Comments[1]
	if cr.Kind != api.CommentChangeRequest || cr.Author != "ben" || cr.Body != "Use a trie, not a scan." || cr.Attempt != 1 {
		t.Fatalf("change request = %+v", cr)
	}
	if got, want := historyKinds(d), "aisha:task.created aisha:task.claimed aisha:task.completed aisha:task.commented ben:task.changes_requested aisha:task.commented"; got != want {
		t.Fatalf("history = %s\nwant      %s", got, want)
	}

	// The next claim carries the feedback, and so does the one after an
	// attempt that produced nothing to review.
	second, ok := claim(t, s, r)
	if !ok || second.Attempt != 2 || bodies(second.Feedback) != "change_request:Use a trie, not a scan." || second.Feedback[0].ID != cr.ID {
		t.Fatalf("second claim = %+v, %v", second, ok)
	}
	if _, err := s.ReleaseAttempt(ctx, r, second.AttemptID, api.ReleaseRequest{Reason: "shutting down"}); err != nil {
		t.Fatal(err)
	}
	third := toReview(t, s, r)
	if third.Attempt != 3 || bodies(third.Feedback) != "change_request:Use a trie, not a scan." {
		t.Fatalf("third claim = %+v", third)
	}

	// A second round: only what was asked since the last reviewed attempt.
	if _, err := s.RequestChanges(ctx, aisha, group, proj, task.Number, api.CommentRequest{Body: "Now add tests."}); err != nil {
		t.Fatal(err)
	}
	fourth, _ := claim(t, s, r)
	if fourth.Attempt != 4 || bodies(fourth.Feedback) != "change_request:Now add tests." || fourth.Feedback[0].Attempt != 3 {
		t.Fatalf("fourth claim = %+v", fourth)
	}

	// Feedback that's deleted before the claim doesn't go out.
	if _, err := s.CompleteAttempt(ctx, r, fourth.AttemptID, api.CompleteRequest{PRURL: "https://github.com/x/y/pull/2"}); err != nil {
		t.Fatal(err)
	}
	withdrawn, err := s.RequestChanges(ctx, ben, group, proj, task.Number, api.CommentRequest{Body: "Rename it."})
	if err != nil {
		t.Fatal(err)
	}
	d = taskDetail(t, s, ben, withdrawn.Number)
	if err := s.DeleteComment(ctx, ben, group, proj, task.Number, d.Comments[len(d.Comments)-1].ID); err != nil {
		t.Fatal(err)
	}
	fifth, _ := claim(t, s, r)
	if fifth.Attempt != 5 || len(fifth.Feedback) != 0 {
		t.Fatalf("fifth claim = %+v", fifth)
	}
}

func TestRequestChangesSupersedesOpenPR(t *testing.T) {
	ctx := context.Background()
	s, aisha := setup(t)
	r, _ := register(t, s, aisha, "macbook")
	addTask(t, s, aisha, "one", "")

	// Without a pull request in play, nothing is superseded.
	c := toReview(t, s, r)
	d := taskDetail(t, s, aisha, c.Task.Number)
	d.PR = &api.PullRequest{Number: 3, State: api.PRFailed}
	if _, err := s.requestChanges(ctx, aisha, group, proj, d.Task, "try again"); err != nil {
		t.Fatal(err)
	}
	if prs, err := s.SupersededPRs(ctx); err != nil || len(prs) != 0 {
		t.Fatalf("superseded = %+v, %v", prs, err)
	}

	c = toReview(t, s, r)
	d = taskDetail(t, s, aisha, c.Task.Number)
	d.PR = &api.PullRequest{Number: 7, URL: "https://github.com/x/y/pull/7", Branch: "jove/recipe-app-1", State: api.PROpen}
	queued, err := s.requestChanges(ctx, aisha, group, proj, d.Task, "smaller diff please")
	if err != nil || queued.Status != api.StatusQueued {
		t.Fatalf("request changes = %+v, %v", queued, err)
	}
	prs, err := s.SupersededPRs(ctx)
	if err != nil || len(prs) != 1 {
		t.Fatalf("superseded = %+v, %v", prs, err)
	}
	pr := prs[0]
	if pr.Task != "weekend-hackers/recipe-app#1" || pr.Number != 7 || pr.URL != d.PR.URL || pr.Branch != "jove/recipe-app-1" {
		t.Fatalf("superseded = %+v", pr)
	}
	if got := historyKinds(taskDetail(t, s, aisha, c.Task.Number)); !strings.HasSuffix(got, "aisha:task.changes_requested aisha:task.pr_superseded") {
		t.Fatalf("history = %s", got)
	}
	if err := s.SupersededPRClosed(ctx, pr.ID); err != nil {
		t.Fatal(err)
	}
	if prs, err := s.SupersededPRs(ctx); err != nil || len(prs) != 0 {
		t.Fatalf("superseded after closing = %+v, %v", prs, err)
	}
}

func TestOpenPR(t *testing.T) {
	for state, want := range map[string]bool{
		api.PROpening: true, api.PROpen: true, api.PRMerged: false, api.PRClosed: false, api.PRFailed: false,
	} {
		if got := openPR(&api.PullRequest{State: state}); got != want {
			t.Errorf("openPR(%s) = %v, want %v", state, got, want)
		}
	}
	if openPR(nil) {
		t.Error("openPR(nil) = true")
	}
}
