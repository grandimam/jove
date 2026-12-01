package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"jove.run/jove/internal/api"
)

// readText returns arg, or stdin when arg is "-", so longer markdown can be
// piped in.
func readText(cmd *cobra.Command, arg string) (string, error) {
	if arg != "-" {
		return arg, nil
	}
	return readSpec(cmd.InOrStdin(), "-")
}

func taskCommentCmd(g *globals) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "comment <owner/project#number | number> <text>",
		Short: "Comment on a task (markdown; \"-\" reads stdin)",
		Example: `  jove task comment weekend-hackers/recipe-app#12 "Ranking looks off for single ingredients."
  cat notes.md | jove task comment 12 - -p weekend-hackers/recipe-app`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			owner, name, n, err := resolveTask(args[0], project)
			if err != nil {
				return err
			}
			body, err := readText(cmd, args[1])
			if err != nil {
				return err
			}
			c, err := g.client().Comment(cmd.Context(), owner, name, n, body)
			if err != nil {
				return err
			}
			return g.print(cmd, c, func(w io.Writer) {
				fmt.Fprintf(w, "✓ commented on %s/%s#%d\n", owner, name, n)
			})
		},
	}
	addProjectFlag(cmd, &project)
	return cmd
}

func taskApproveCmd(g *globals) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "approve <owner/project#number | number>",
		Short: "Accept the work on a task in review and mark it done",
		Long: `Accept the work on a task in review and mark it done.

A task with an open pull request is done when the pull request is merged on
GitHub, so approve it there instead.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			owner, name, n, err := resolveTask(args[0], project)
			if err != nil {
				return err
			}
			t, err := g.client().ApproveTask(cmd.Context(), owner, name, n)
			if err != nil {
				return err
			}
			return g.print(cmd, t, func(w io.Writer) {
				fmt.Fprintf(w, "✓ approved %s  %s\n", t.Ref(), t.Title)
			})
		},
	}
	addProjectFlag(cmd, &project)
	return cmd
}

func taskRequestChangesCmd(g *globals) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "request-changes <owner/project#number | number> <feedback>",
		Short: "Send a task in review back to the queue with feedback for the next attempt",
		Long: `Send a task in review back to the queue with feedback for the next attempt.

The feedback is saved as a comment, and the runner that picks the task up
next hands it to its agent. Pass "-" to read the feedback from stdin.`,
		Example: `  jove task request-changes weekend-hackers/recipe-app#12 "Use a trie instead of scanning every recipe."`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			owner, name, n, err := resolveTask(args[0], project)
			if err != nil {
				return err
			}
			feedback, err := readText(cmd, args[1])
			if err != nil {
				return err
			}
			t, err := g.client().RequestChanges(cmd.Context(), owner, name, n, feedback)
			if err != nil {
				return err
			}
			return g.print(cmd, t, func(w io.Writer) {
				fmt.Fprintf(w, "✓ requested changes on %s; it's queued for another attempt\n", t.Ref())
			})
		},
	}
	addProjectFlag(cmd, &project)
	return cmd
}

func printComments(w io.Writer, comments []api.TaskComment) {
	if len(comments) == 0 {
		return
	}
	fmt.Fprintln(w, "\ncomments")
	for i, c := range comments {
		if i > 0 {
			fmt.Fprintln(w)
		}
		head := c.Author + " · " + ago(c.CreatedAt)
		if c.Kind == api.CommentChangeRequest {
			head += fmt.Sprintf(" · requested changes to attempt #%d", c.Attempt)
		}
		if c.EditedAt != nil {
			head += " · edited"
		}
		fmt.Fprintln(w, "  "+head)
		for _, line := range strings.Split(strings.TrimRight(c.Body, "\n"), "\n") {
			fmt.Fprintln(w, "    "+line)
		}
	}
}
