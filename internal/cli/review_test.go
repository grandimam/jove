package cli

import (
	"context"
	"strings"
	"testing"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/client"
)

func TestReviewCommands(t *testing.T) {
	ctx := context.Background()
	c := newCLI(t)
	p := "weekend-hackers/recipe-app"
	c.ok("group", "create", "weekend-hackers")
	c.ok("project", "create", p)
	c.ok("task", "add", "Add search", "-p", p)

	// A runner sends the task to review with a pull request.
	reg, err := client.New(c.url).RegisterRunner(ctx, api.RegisterRunnerRequest{Name: "laptop", Agent: "fake", Projects: []string{p}})
	if err != nil {
		t.Fatal(err)
	}
	rc := client.New(c.url).WithToken(reg.Token)
	review := func() api.Claim {
		t.Helper()
		claim, ok, err := rc.NextTask(ctx, 0)
		if err != nil || !ok {
			t.Fatalf("claim: %v %v", ok, err)
		}
		if _, err := rc.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{PRURL: "https://github.com/x/y/pull/1"}); err != nil {
			t.Fatal(err)
		}
		return claim
	}
	review()

	contains(t, c.ok("task", "comment", p+"#1", "Ranking looks off."), "✓ commented on "+p+"#1")
	contains(t, c.ok("task", "comment", "1", "-", "-p", p), "✓ commented on "+p+"#1") // from stdin
	contains(t, c.ok("task", "request-changes", p+"#1", "Use a trie."), "✓ requested changes on "+p+"#1")
	show := c.ok("task", "show", p+"#1")
	contains(t, show, "comments", "dev · just now\n    Ranking looks off.", "spec from stdin",
		"requested changes to attempt #1\n    Use a trie.", "task.commented", "task.changes_requested")
	if strings.Index(show, "comments") > strings.Index(show, "history") {
		t.Errorf("comments should come before history:\n%s", show)
	}

	if claim := review(); len(claim.Feedback) != 1 || claim.Feedback[0].Body != "Use a trie." {
		t.Fatalf("feedback = %+v", claim.Feedback)
	}
	contains(t, c.ok("task", "approve", "1", "-p", p), "✓ approved "+p+"#1  Add search")
	if _, err := c.run("task", "approve", p+"#1"); err == nil || !strings.Contains(err.Error(), "is done, not in review") {
		t.Errorf("approving twice: %v", err)
	}
	if _, err := c.run("task", "request-changes", p+"#1", ""); err == nil || !strings.Contains(err.Error(), "say what should change") {
		t.Errorf("empty feedback: %v", err)
	}
}
