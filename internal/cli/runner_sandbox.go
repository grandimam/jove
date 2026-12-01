package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/runner/agents"
	"jove.run/jove/internal/sandbox"
)

// sandboxMode is what a runner reports about its sandbox when it registers.
func sandboxMode(sb sandbox.Sandbox) string {
	if sb == nil {
		return api.SandboxNone
	}
	return sb.Name()
}

// describeMode tells the member starting a runner how its agent will work:
// in the sandbox, or without one, and what --trust-tasks and
// --unsafe-no-sandbox change.
func describeMode(out io.Writer, a agents.Agent, sb sandbox.Sandbox, noSandbox error, trust, unsafe bool) {
	m, real := a.(interface{ Mode() string })
	if !real {
		fmt.Fprintf(out, "  the fake agent only pretends to work; use --agent %s for real work\n", strings.Join(agents.Real, ", --agent "))
		return
	}
	if _, ok := a.(agents.Sandboxed); ok && sb != nil {
		fmt.Fprintf(out, "  sandbox: %s. Every task runs in it: %s may run commands, but sees only the task's clone and an empty home directory, and reaches only its own servers\n", sb.Name(), a.Name())
		if trust {
			fmt.Fprintf(out, "  (--trust-tasks changes nothing with a sandbox)\n")
		}
		if unsafe {
			fmt.Fprintf(out, "  (--unsafe-no-sandbox changes nothing: this machine has a sandbox)\n")
		}
		return
	}

	why := "this machine has none"
	if noSandbox != nil {
		why = strings.TrimPrefix(noSandbox.Error(), sandbox.ErrUnavailable.Error()+": ")
		if !errors.Is(noSandbox, sandbox.ErrUnavailable) {
			why = "couldn't check for one: " + why
		}
	}
	fmt.Fprintf(out, "  no sandbox (%s)\n", why)
	fmt.Fprintf(out, "  %s %s\n", a.Name(), m.Mode())
	if !trust {
		fmt.Fprintf(out, "  (--trust-tasks lets it run commands; see `jove runner start --help`)\n")
	}
	if !unsafe {
		fmt.Fprintf(out, "  tasks from public groups are refused without a sandbox (see --unsafe-no-sandbox in `jove runner start --help`)\n")
		return
	}
	bar := "  ⚠ " + strings.Repeat("━", 66)
	fmt.Fprintln(out, bar)
	fmt.Fprintln(out, "  ⚠ UNSAFE: --unsafe-no-sandbox. This runner takes tasks from public groups")
	fmt.Fprintln(out, "  ⚠ without a sandbox. Anyone who joins those groups can write tasks that")
	if trust {
		fmt.Fprintln(out, "  ⚠ drive your agent, and with --trust-tasks it runs any command they ask")
		fmt.Fprintln(out, "  ⚠ for, as you, on this machine.")
	} else {
		fmt.Fprintln(out, "  ⚠ drive your agent on this machine, held back only by its own mode.")
	}
	fmt.Fprintln(out, bar)
}

// agentAndSandbox is a runner's agent with how it's confined, for the
// runner list: "claude (seatbelt)", "codex (no sandbox)".
func agentAndSandbox(r api.Runner) string {
	switch {
	case r.Sandbox == "": // an older server
		return r.Agent
	case r.Sandbox == api.SandboxNone && r.UnsafeNoSandbox:
		return r.Agent + " (no sandbox, unsafe)"
	case r.Sandbox == api.SandboxNone:
		return r.Agent + " (no sandbox)"
	}
	return r.Agent + " (" + r.Sandbox + ")"
}
