package runner

import (
	"strings"
	"testing"

	"jove.run/jove/internal/api"
)

func TestPromptCarriesReviewFeedback(t *testing.T) {
	task := api.Task{Title: "Add search", Spec: "Search recipes by ingredient."}
	repo := &api.RepoAccess{FullName: "acme/recipes", DefaultBranch: "main"}

	plain := prompt(task, repo, nil)
	if strings.Contains(plain, "reviewers asked") {
		t.Fatalf("no feedback, but the prompt mentions review:\n%s", plain)
	}
	if !strings.Contains(plain, "acme/recipes (branch main)") || !strings.Contains(plain, "Search recipes by ingredient.") {
		t.Fatalf("prompt is missing the repo or spec:\n%s", plain)
	}

	got := prompt(task, repo, []api.TaskComment{
		{Author: "ben", Attempt: 1, Body: "Make it case-insensitive.\nAnd add a test."},
		{Author: "aisha", Body: "Keep the old endpoint working."},
	})
	for _, want := range []string{
		"reviewers asked for these changes",
		"- ben (on attempt 1):\n  Make it case-insensitive.\n  And add a test.",
		"- aisha:\n  Keep the old endpoint working.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt missing %q:\n%s", want, got)
		}
	}
	if strings.Index(got, "ben") > strings.Index(got, "aisha") {
		t.Errorf("feedback out of order:\n%s", got)
	}
}
