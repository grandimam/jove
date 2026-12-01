package server_test

import (
	"context"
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

// finishWithPR has the runner claim the next task and send it to review.
func finishWithPR(t *testing.T, rc *client.Client) api.Claim {
	t.Helper()
	ctx := context.Background()
	claim, ok, err := rc.NextTask(ctx, 0)
	if err != nil || !ok {
		t.Fatalf("claim = %+v, %v, %v", claim, ok, err)
	}
	if _, err := rc.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{PRURL: "https://github.com/x/y/pull/1"}); err != nil {
		t.Fatal(err)
	}
	return claim
}

func TestReview(t *testing.T) {
	ctx := context.Background()
	c, base := newServer(t)
	project(t, c)
	rc := runnerClient(t, c, "macbook")
	task := addTask(t, c, "Add search")
	const owner, proj = "weekend-hackers", "recipe-app"

	first := finishWithPR(t, rc)
	if len(first.Feedback) != 0 {
		t.Fatalf("first claim has feedback %+v", first.Feedback)
	}

	note, err := c.Comment(ctx, owner, proj, task.Number, "Looks **close**.")
	if err != nil || note.Author != "dev" || note.Kind != api.CommentNote || note.Body != "Looks **close**." {
		t.Fatalf("comment = %+v, %v", note, err)
	}
	if edited, err := c.EditComment(ctx, owner, proj, task.Number, note.ID, "Looks close."); err != nil || edited.Body != "Looks close." || edited.EditedAt == nil {
		t.Fatalf("edit = %+v, %v", edited, err)
	}
	_, err = c.Comment(ctx, owner, proj, task.Number, "")
	wantStatus(t, err, http.StatusBadRequest, api.CodeInvalid)
	_, err = c.EditComment(ctx, owner, proj, task.Number, 999, "x")
	wantStatus(t, err, http.StatusNotFound, api.CodeNotFound)

	_, err = c.RequestChanges(ctx, owner, proj, task.Number, "  ")
	wantStatus(t, err, http.StatusBadRequest, api.CodeInvalid)
	queued, err := c.RequestChanges(ctx, owner, proj, task.Number, "Use a trie.")
	if err != nil || queued.Status != api.StatusQueued {
		t.Fatalf("request changes = %+v, %v", queued, err)
	}
	_, err = c.ApproveTask(ctx, owner, proj, task.Number)
	wantStatus(t, err, http.StatusConflict, api.CodeConflict)

	// The next attempt's claim carries the feedback.
	second := finishWithPR(t, rc)
	if second.Attempt != 2 || len(second.Feedback) != 1 || second.Feedback[0].Body != "Use a trie." ||
		second.Feedback[0].Kind != api.CommentChangeRequest || second.Feedback[0].Author != "dev" {
		t.Fatalf("second claim = %+v", second)
	}
	done, err := c.ApproveTask(ctx, owner, proj, task.Number)
	if err != nil || done.Status != api.StatusDone {
		t.Fatalf("approve = %+v, %v", done, err)
	}

	if err := c.DeleteComment(ctx, owner, proj, task.Number, note.ID); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, c.DeleteComment(ctx, owner, proj, task.Number, note.ID), http.StatusNotFound, api.CodeNotFound)

	d, err := c.GetTask(ctx, owner, proj, task.Number)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Comments) != 1 || d.Comments[0].Kind != api.CommentChangeRequest || d.Comments[0].Attempt != 1 {
		t.Fatalf("comments = %+v", d.Comments)
	}
	if d.Can != (api.TaskAbilities{Comment: true, Review: true, Moderate: true}) {
		t.Fatalf("can = %+v", d.Can)
	}
	var kinds []string
	for _, e := range d.History {
		kinds = append(kinds, e.Kind)
	}
	want := "task.created task.claimed task.completed task.commented task.changes_requested task.claimed task.completed task.approved task.comment_deleted"
	if got := strings.Join(kinds, " "); got != want {
		t.Fatalf("history = %s\nwant      %s", got, want)
	}

	req, _ := http.NewRequest(http.MethodDelete, base+"/v1/projects/weekend-hackers/recipe-app/tasks/1/comments/abc", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("bad comment id: status %d", resp.StatusCode)
	}
}

// Signed-out visitors read a public group's comments but can't add any.
func TestSignedOutVisitorsReadComments(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	aisha, err := st.EnsureUser(ctx, "aisha")
	if err != nil {
		t.Fatal(err)
	}
	public := "public"
	if _, err := st.CreateGroup(ctx, aisha, api.CreateGroupRequest{Handle: "weekend-hackers"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateGroup(ctx, aisha, "weekend-hackers", api.UpdateGroupRequest{Visibility: &public}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProject(ctx, aisha, api.CreateProjectRequest{Owner: "weekend-hackers", Name: "recipe-app"}); err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateTask(ctx, aisha, "weekend-hackers", "recipe-app", api.CreateTaskRequest{Title: "Add search"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddComment(ctx, aisha, "weekend-hackers", "recipe-app", task.Number, api.CommentRequest{Body: "Help wanted"}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(server.New(server.Config{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}))
	t.Cleanup(srv.Close)
	anon := client.New(srv.URL)

	d, err := anon.GetTask(ctx, "weekend-hackers", "recipe-app", task.Number)
	if err != nil || len(d.Comments) != 1 || d.Comments[0].Body != "Help wanted" || d.Can != (api.TaskAbilities{}) {
		t.Fatalf("signed-out task = %+v, %v", d, err)
	}
	_, err = anon.Comment(ctx, "weekend-hackers", "recipe-app", task.Number, "me!")
	wantStatus(t, err, http.StatusUnauthorized, api.CodeSignInRequired)
	_, err = anon.ApproveTask(ctx, "weekend-hackers", "recipe-app", task.Number)
	wantStatus(t, err, http.StatusUnauthorized, api.CodeSignInRequired)
	_, err = anon.RequestChanges(ctx, "weekend-hackers", "recipe-app", task.Number, "redo")
	wantStatus(t, err, http.StatusUnauthorized, api.CodeSignInRequired)
}
