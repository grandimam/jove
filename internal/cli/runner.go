package cli

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/naming"
	"jove.run/jove/internal/runner"
	"jove.run/jove/internal/runner/agents"
)

func runnerCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "runner", Short: "Run tasks on this machine with your own agent"}
	cmd.AddCommand(runnerStartCmd(g), runnerListCmd(g))
	return cmd
}

func runnerStartCmd(g *globals) *cobra.Command {
	var (
		name, agent  string
		projects     []string
		fakeDuration time.Duration
		fakeFailRate float64
		maxTasks     int
		// Scheduling: what this runner takes and its daily caps.
		tags            []string
		includeUntagged bool
		maxTasksPerDay  int
		maxAgentTime    time.Duration
	)
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start a runner that picks up tasks from your projects",
		Long: `Start a runner on this machine. It waits for tasks from the projects you
list, runs each one with your local agent, and reports back.

Your agent's login never leaves this machine. Ctrl-C hands the current task
back to the queue; a second Ctrl-C quits immediately.

Starting a runner with the same name again replaces the old one.`,
		Example: `  jove runner start -p weekend-hackers/recipe-app
  jove runner start --name second -p weekend-hackers/recipe-app --fake-duration 20s`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if len(projects) == 0 {
				return fmt.Errorf("which projects should this runner serve? Pass -p owner/project (repeatable) or set JOVE_PROJECT")
			}
			for _, p := range projects {
				if _, _, err := naming.ParseProject(p); err != nil {
					return err
				}
			}
			var a agents.Agent
			switch agent {
			case "fake":
				a = &agents.Fake{Duration: fakeDuration, FailRate: fakeFailRate}
			default:
				return fmt.Errorf("unknown agent %q (only \"fake\" exists so far; real agents come in a later milestone)", agent)
			}

			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			go func() {
				<-ctx.Done()
				stop() // a second Ctrl-C kills the process
			}()

			c := g.client()
			reg, err := c.RegisterRunner(ctx, api.RegisterRunnerRequest{Name: name, Agent: a.Name(), Projects: projects,
				Tags: tags, IncludeUntagged: &includeUntagged, MaxTasksPerDay: maxTasksPerDay,
				MaxAgentMinutesPerDay: int((maxAgentTime + time.Minute - 1) / time.Minute)})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "✓ runner %s is up · agent: %s · serving %s\n", reg.Runner.Name, reg.Runner.Agent, strings.Join(reg.Runner.Projects, ", "))
			fmt.Fprintf(out, "  your agent's login stays on this machine\n")
			fmt.Fprintf(out, "  waiting for tasks (Ctrl-C to stop)\n")

			return runner.Run(ctx, runner.Config{
				Client:   c.WithToken(reg.Token),
				Agent:    a,
				Out:      out,
				MaxTasks: maxTasks,
			})
		},
	}
	var defaultProjects []string
	if p := os.Getenv("JOVE_PROJECT"); p != "" {
		defaultProjects = []string{p}
	}
	cmd.Flags().StringVar(&name, "name", defaultRunnerName(), "name for this runner, unique among your runners")
	cmd.Flags().StringSliceVarP(&projects, "project", "p", defaultProjects, "project to serve, as owner/name (repeatable; env JOVE_PROJECT)")
	cmd.Flags().StringVar(&agent, "agent", "fake", "agent to run tasks with")
	cmd.Flags().DurationVar(&fakeDuration, "fake-duration", 10*time.Second, "how long the fake agent takes per task")
	cmd.Flags().Float64Var(&fakeFailRate, "fake-fail-rate", 0, "chance (0-1) that the fake agent fails a task")
	cmd.Flags().IntVar(&maxTasks, "max-tasks", 0, "stop after this many tasks (0 = keep going)")
	cmd.Flags().StringSliceVar(&tags, "tags", nil, "only take tasks with one of these tags, e.g. frontend,go (default: any task)")
	cmd.Flags().BoolVar(&includeUntagged, "include-untagged", true, "with --tags, also take tasks that have no tags")
	cmd.Flags().IntVar(&maxTasksPerDay, "max-tasks-per-day", 0, "take at most this many tasks in any 24 hours (0 = no cap)")
	cmd.Flags().DurationVar(&maxAgentTime, "max-agent-time-per-day", 0, "stop taking tasks once the agent has worked this long in the last 24 hours, e.g. 3h (0 = no cap)")
	return cmd
}

func runnerListCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List your runners",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			runners, err := g.client().ListRunners(cmd.Context())
			if err != nil {
				return err
			}
			return g.print(cmd, runners, func(w io.Writer) {
				if len(runners) == 0 {
					fmt.Fprintln(w, "No runners yet. Start one: jove runner start -p <owner>/<project>")
					return
				}
				tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
				fmt.Fprintln(tw, "RUNNER\tAGENT\tSTATUS\tWORKING ON\tSERVES")
				for _, r := range runners {
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.Name, r.Agent, runnerStatus(r), orDash(r.Current), strings.Join(r.Projects, ", "))
				}
				tw.Flush()
			})
		},
	}
}

func runnerStatus(r api.Runner) string {
	switch {
	case r.Online && r.Current != "":
		return "● busy"
	case r.Online:
		return "● idle"
	case r.LastSeenAt != nil:
		return "○ offline, seen " + ago(*r.LastSeenAt)
	}
	return "○ offline"
}

var notHandleChars = regexp.MustCompile(`[^a-z0-9]+`)

// defaultRunnerName derives a valid name from the hostname: "Aishas-MacBook.local" → "aishas-macbook".
func defaultRunnerName() string {
	host, _ := os.Hostname()
	host, _, _ = strings.Cut(strings.ToLower(host), ".")
	name := strings.Trim(notHandleChars.ReplaceAllString(host, "-"), "-")
	if len(name) > naming.MaxHandleLen {
		name = strings.TrimRight(name[:naming.MaxHandleLen], "-")
	}
	if naming.ValidateHandle(name) != nil {
		return "runner"
	}
	return name
}
