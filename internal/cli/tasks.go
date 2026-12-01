package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"jove.run/jove/internal/api"
)

func taskCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "task", Short: "Add, list, show, review and cancel tasks"}
	cmd.AddCommand(taskAddCmd(g), taskListCmd(g), taskShowCmd(g), taskCancelCmd(g), taskRetryCmd(g))
	cmd.AddCommand(taskCommentCmd(g), taskApproveCmd(g), taskRequestChangesCmd(g))
	return cmd
}

func taskAddCmd(g *globals) *cobra.Command {
	var project, spec, specFile, priority string
	var tags []string
	cmd := &cobra.Command{
		Use:   "add <title>",
		Short: "Queue a task for the group's runners",
		Example: `  jove task add "Add search by ingredient" -p weekend-hackers/recipe-app --tag backend
  jove task add "Fix flaky login test" --spec-file notes.md --priority high`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			owner, name, err := requireProject(project)
			if err != nil {
				return err
			}
			if spec != "" && specFile != "" {
				return errors.New("use --spec or --spec-file, not both")
			}
			if specFile != "" {
				if spec, err = readSpec(cmd.InOrStdin(), specFile); err != nil {
					return err
				}
			}
			t, err := g.client().CreateTask(cmd.Context(), owner, name, api.CreateTaskRequest{
				Title: args[0], Spec: spec, Tags: tags, Priority: priority,
			})
			if err != nil {
				return err
			}
			return g.print(cmd, t, func(w io.Writer) {
				fmt.Fprintf(w, "✓ queued %s  %s\n", t.Ref(), t.Title)
			})
		},
	}
	addProjectFlag(cmd, &project)
	cmd.Flags().StringVar(&spec, "spec", "", "what done looks like, in markdown")
	cmd.Flags().StringVar(&specFile, "spec-file", "", `read the spec from a file ("-" for stdin)`)
	cmd.Flags().StringSliceVarP(&tags, "tag", "t", nil, "tag the task (repeat, or comma-separate)")
	cmd.Flags().StringVar(&priority, "priority", "", "low, normal or high (default normal)")
	return cmd
}

func readSpec(stdin io.Reader, path string) (string, error) {
	var b []byte
	var err error
	if path == "-" {
		b, err = io.ReadAll(stdin)
	} else {
		b, err = os.ReadFile(path)
	}
	if err != nil {
		return "", fmt.Errorf("reading spec: %w", err)
	}
	return string(b), nil
}

func taskListCmd(g *globals) *cobra.Command {
	var project, status string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List a project's tasks",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			owner, name, err := requireProject(project)
			if err != nil {
				return err
			}
			tasks, err := g.client().ListTasks(cmd.Context(), owner, name, status)
			if err != nil {
				return err
			}
			return g.print(cmd, tasks, func(w io.Writer) {
				if len(tasks) == 0 {
					fmt.Fprintln(w, "No tasks.")
					return
				}
				tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
				fmt.Fprintln(tw, "#\tSTATUS\tPRIORITY\tTITLE\tTAGS\tCREATED")
				for _, t := range tasks {
					fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\n",
						t.Number, t.Status, t.Priority, truncate(t.Title, 60), orDash(strings.Join(t.Tags, ",")), ago(t.CreatedAt))
				}
				tw.Flush()
			})
		},
	}
	addProjectFlag(cmd, &project)
	cmd.Flags().StringVar(&status, "status", "", "only tasks with this status")
	return cmd
}

func taskShowCmd(g *globals) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "show <owner/project#number | number>",
		Short: "Show a task's spec and history",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			owner, name, n, err := resolveTask(args[0], project)
			if err != nil {
				return err
			}
			t, err := g.client().GetTask(cmd.Context(), owner, name, n)
			if err != nil {
				return err
			}
			return g.print(cmd, t, func(w io.Writer) { printTask(w, t) })
		},
	}
	addProjectFlag(cmd, &project)
	return cmd
}

func printTask(w io.Writer, t api.TaskDetail) {
	fmt.Fprintf(w, "%s  %s\n\n", t.Ref(), t.Title)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "  status\t%s\n", t.Status)
	fmt.Fprintf(tw, "  priority\t%s\n", t.Priority)
	fmt.Fprintf(tw, "  tags\t%s\n", orDash(strings.Join(t.Tags, ", ")))
	fmt.Fprintf(tw, "  created\tby %s, %s\n", t.CreatedBy, ago(t.CreatedAt))
	if t.Runner != "" {
		fmt.Fprintf(tw, "  runner\t%s\n", t.Runner)
	}
	tw.Flush()
	if t.Spec != "" {
		fmt.Fprintln(w, "\nspec")
		for _, line := range strings.Split(strings.TrimRight(t.Spec, "\n"), "\n") {
			fmt.Fprintln(w, "  "+line)
		}
	}
	if len(t.AttemptLog) > 0 {
		fmt.Fprintln(w, "\nattempts")
		tw = tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		for _, a := range t.AttemptLog {
			note := a.Summary
			if a.Error != "" {
				note = a.Error
			}
			if a.PRURL != "" {
				note = a.PRURL
			}
			fmt.Fprintf(tw, "  #%d\t%s\t%s\t%s\t%s\n", a.Number, a.Runner, a.Outcome, ago(a.StartedAt), note)
		}
		tw.Flush()
	}
	printComments(w, t.Comments)
	if len(t.History) > 0 {
		fmt.Fprintln(w, "\nhistory")
		tw = tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		for _, e := range t.History {
			who := e.Actor
			switch {
			case e.Runner != "":
				who = e.Runner
			case who == "":
				who = "jove"
			}
			fmt.Fprintf(tw, "  %s\t%s\t%s\n", ago(e.At), who, e.Kind)
		}
		tw.Flush()
	}
}

func taskRetryCmd(g *globals) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "retry <owner/project#number | number>",
		Short: "Queue a failed or canceled task again",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			owner, name, n, err := resolveTask(args[0], project)
			if err != nil {
				return err
			}
			t, err := g.client().RetryTask(cmd.Context(), owner, name, n)
			if err != nil {
				return err
			}
			return g.print(cmd, t, func(w io.Writer) {
				fmt.Fprintf(w, "✓ queued %s again  %s\n", t.Ref(), t.Title)
			})
		},
	}
	addProjectFlag(cmd, &project)
	return cmd
}

func taskCancelCmd(g *globals) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "cancel <owner/project#number | number>",
		Short: "Cancel a task that hasn't finished",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			owner, name, n, err := resolveTask(args[0], project)
			if err != nil {
				return err
			}
			t, err := g.client().CancelTask(cmd.Context(), owner, name, n)
			if err != nil {
				return err
			}
			return g.print(cmd, t, func(w io.Writer) {
				fmt.Fprintf(w, "✓ canceled %s  %s\n", t.Ref(), t.Title)
			})
		},
	}
	addProjectFlag(cmd, &project)
	return cmd
}
