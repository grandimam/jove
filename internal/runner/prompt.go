package runner

import (
	"fmt"
	"strings"

	"jove.run/jove/internal/api"
)

// prompt is everything the agent is told: the task, and how working for jove
// differs from working for a person at a keyboard.
func prompt(t api.Task, repo *api.RepoAccess) string {
	var b strings.Builder
	if repo != nil {
		fmt.Fprintf(&b, "You're in a fresh clone of the GitHub repository %s", repo.FullName)
		if repo.DefaultBranch != "" {
			fmt.Fprintf(&b, " (branch %s)", repo.DefaultBranch)
		}
		b.WriteString(". Someone asked for the change below through jove, which shares a group's work among its members' coding agents.\n\n")
	}
	fmt.Fprintf(&b, "Task: %s\n", strings.TrimSpace(t.Title))
	if spec := strings.TrimSpace(t.Spec); spec != "" {
		fmt.Fprintf(&b, "\n%s\n", spec)
	}
	b.WriteString(`
How to work:
- Make the change by editing files in this directory. If the repository has an AGENTS.md, CLAUDE.md or CONTRIBUTING.md, read it first and follow it.
- Don't commit, push or create branches. jove collects the files you changed and opens the pull request itself.
- Finish with a short summary of what you changed, and anything you couldn't do. jove shows it on the task.
`)
	return b.String()
}
