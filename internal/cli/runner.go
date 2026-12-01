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
	"jove.run/jove/internal/sandbox"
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
		trustTasks   bool
		keepWorkdir  bool
		unsafe       bool // --unsafe-no-sandbox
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
list, clones the project's repository for each one, runs your local agent in
the clone, and sends back the files it changed. jove opens the pull request;
the runner never pushes.

Your agent's login never leaves this machine; the jove server never sees it.
Ctrl-C hands the current task back to the queue; a second Ctrl-C quits
immediately. Starting a runner with the same name again replaces the old one.

The sandbox. On macOS (Seatbelt), and on Linux with bubblewrap installed,
every task runs in a sandbox, your own tasks included. Inside it the agent
may run commands, like the project's tests, but it sees only the task's
clone and an empty home directory, can't change the clone's .git, and can
reach only its own servers. Your files and SSH keys stay out of its reach;
only the agent's own login goes in. Claude Code signs in with
CLAUDE_CODE_OAUTH_TOKEN if it's set (run ` + "`claude setup-token`" + ` once;
recommended for public groups), else through your Keychain, read-only.

Without a sandbox, tasks from public groups (where anyone who joins can
write tasks) are refused, and each agent runs as you in the most
restrictive mode it has that still lets it edit files:

  claude    Claude Code. Reads and edits files in the clone only: no shell
            commands, web fetch or MCP servers, and the repository's and
            your own Claude settings (hooks included) are ignored.
  codex     Codex. Edits files, and runs commands in Codex's sandbox: they
            can write only inside the clone and temporary directories and
            can't use the network, but they can read files elsewhere on
            this machine. Codex can't be run without a shell.
  opencode  opencode. Reads and edits files in the clone only: no shell
            commands, web access or subagents, and the repository's own
            opencode config and plugins are ignored.
  fake      Pretends to work, without touching the clone. For trying jove.

--trust-tasks matters only without a sandbox. It lets the agent run any
command as you, with network access (claude: --dangerously-skip-permissions;
codex: --sandbox danger-full-access; opencode: shell, web and subagents
allowed). Anyone who can add a task can tell your agent what to do, so only
use it for projects whose tasks and code you trust. With a sandbox it
changes nothing: there the agent may always run commands, confined.

--unsafe-no-sandbox also matters only without a sandbox. It takes tasks from
public groups anyway, with a warning on every task. With --trust-tasks too,
anyone who joins those groups can run commands on this machine as you.`,
		Example: `  jove runner start --agent claude -p weekend-hackers/recipe-app
  CLAUDE_CODE_OAUTH_TOKEN=... jove runner start --agent claude -p open-source/website
  jove runner start --agent codex --trust-tasks -p weekend-hackers/recipe-app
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
			if agent == "fake" {
				a = &agents.Fake{Duration: fakeDuration, FailRate: fakeFailRate}
			} else {
				var ok bool
				if a, ok = agents.New(agent, trustTasks); !ok {
					return fmt.Errorf("unknown agent %q: choose %s or fake", agent, strings.Join(agents.Real, ", "))
				}
			}
			if c, ok := a.(agents.Checker); ok {
				if err := c.Check(); err != nil {
					return err
				}
			}
			if a.NeedsRepo() {
				if err := runner.CheckGit(); err != nil {
					return err
				}
			}

			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			go func() {
				<-ctx.Done()
				stop() // a second Ctrl-C kills the process
			}()

			sb, noSandbox := sandbox.Detect() // nil, and why, when this machine has none

			c := g.client()
			reg, err := c.RegisterRunner(ctx, api.RegisterRunnerRequest{Name: name, Agent: a.Name(), Projects: projects,
				Tags: tags, IncludeUntagged: &includeUntagged, MaxTasksPerDay: maxTasksPerDay,
				MaxAgentMinutesPerDay: int((maxAgentTime + time.Minute - 1) / time.Minute),
				Sandbox:               sandboxMode(sb), UnsafeNoSandbox: unsafe && sb == nil})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "✓ runner %s is up · agent: %s · serving %s\n", reg.Runner.Name, reg.Runner.Agent, strings.Join(reg.Runner.Projects, ", "))
			describeMode(out, a, sb, noSandbox, trustTasks, unsafe)
			fmt.Fprintf(out, "  your agent's login stays on this machine\n")
			fmt.Fprintf(out, "  waiting for tasks (Ctrl-C to stop)\n")

			return runner.Run(ctx, runner.Config{
				Client:          c.WithToken(reg.Token),
				Agent:           a,
				Out:             out,
				MaxTasks:        maxTasks,
				KeepWorkdir:     keepWorkdir,
				Sandbox:         sb,
				UnsafeNoSandbox: unsafe,
			})
		},
	}
	var defaultProjects []string
	if p := os.Getenv("JOVE_PROJECT"); p != "" {
		defaultProjects = []string{p}
	}
	cmd.Flags().StringVar(&name, "name", defaultRunnerName(), "name for this runner, unique among your runners")
	cmd.Flags().StringSliceVarP(&projects, "project", "p", defaultProjects, "project to serve, as owner/name (repeatable; env JOVE_PROJECT)")
	cmd.Flags().StringVar(&agent, "agent", "fake", "agent to run tasks with: "+strings.Join(agents.Real, ", ")+", or fake (pretends to work)")
	cmd.Flags().BoolVar(&trustTasks, "trust-tasks", false, "on a machine without a sandbox, let the agent run any command as you, with network access (by default it may only edit files in the task's clone, or for codex run sandboxed commands). No effect with a sandbox, where the agent may always run commands, confined; see above")
	cmd.Flags().BoolVar(&unsafe, "unsafe-no-sandbox", false, "on a machine without a sandbox, take tasks from public groups anyway, with a warning on every task: anyone who joins those groups can then drive your agent here. No effect with a sandbox")
	cmd.Flags().BoolVar(&keepWorkdir, "keep-workdir", false, "keep each task's clone after the task ends, for debugging (clones go in "+runner.DefaultWorkRoot()+")")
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
				now := time.Now()
				for _, r := range runners {
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.Name, agentAndSandbox(r), runnerStatus(r, now), orDash(r.Current), strings.Join(r.Projects, ", "))
				}
				tw.Flush()
			})
		},
	}
}

// runnerStatus is what a runner is doing at now. A runner resting at a daily
// cap is online but takes no tasks until the cap lifts; a busy one is still
// finishing the task that reached it.
func runnerStatus(r api.Runner, now time.Time) string {
	switch {
	case r.Online && r.Current != "":
		return "● busy"
	case r.Online && r.CappedUntil != nil && r.CappedUntil.After(now):
		return "● resting " + restingUntil(*r.CappedUntil, r.CappedBy, now)
	case r.Online:
		return "● idle"
	case r.LastSeenAt != nil:
		return "○ offline, seen " + ago(*r.LastSeenAt)
	}
	return "○ offline"
}

// restingUntil says when a daily cap lifts, in local time, and which cap it
// is: "until 14:00 (daily task cap)", with the date if it isn't today.
func restingUntil(until time.Time, by string, now time.Time) string {
	until, now = until.Local(), now.Local()
	layout := "15:04"
	if y, m, d := until.Date(); y != now.Year() || m != now.Month() || d != now.Day() {
		layout = "Jan 2 15:04"
	}
	why := "daily task cap"
	if by == api.CapAgentTime {
		why = "daily agent time cap"
	}
	return fmt.Sprintf("until %s (%s)", until.Format(layout), why)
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
