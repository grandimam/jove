package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/runner/agents"
	"jove.run/jove/internal/sandbox"
)

func TestRunnerReportsItsSandbox(t *testing.T) {
	c := newCLI(t)
	c.ok("group", "create", "weekend-hackers")
	c.ok("project", "create", "weekend-hackers/recipe-app")
	p := "weekend-hackers/recipe-app"
	c.ok("task", "add", "One", "-p", p)

	sb, _ := sandbox.Detect()
	out := c.ok("runner", "start", "--name", "laptop", "-p", p, "--fake-duration", "1ms", "--max-tasks", "1", "--unsafe-no-sandbox")
	contains(t, out, "✓ runner dev/laptop is up")

	var runners []api.Runner
	if err := json.Unmarshal([]byte(c.ok("--json", "runner", "list")), &runners); err != nil || len(runners) != 1 {
		t.Fatalf("runners = %+v, %v", runners, err)
	}
	r := runners[0]
	if r.Sandbox != sandboxMode(sb) || r.UnsafeNoSandbox != (sb == nil) {
		t.Errorf("registered with sandbox %q, unsafe %v; this machine's is %q", r.Sandbox, r.UnsafeNoSandbox, sandboxMode(sb))
	}
	contains(t, c.ok("runner", "list"), "dev/laptop", agentAndSandbox(r))
}

func TestAgentAndSandbox(t *testing.T) {
	for _, tc := range []struct {
		r    api.Runner
		want string
	}{
		{api.Runner{Agent: "claude", Sandbox: api.SandboxSeatbelt}, "claude (seatbelt)"},
		{api.Runner{Agent: "codex", Sandbox: api.SandboxBubblewrap}, "codex (bubblewrap)"},
		{api.Runner{Agent: "codex", Sandbox: api.SandboxNone}, "codex (no sandbox)"},
		{api.Runner{Agent: "opencode", Sandbox: api.SandboxNone, UnsafeNoSandbox: true}, "opencode (no sandbox, unsafe)"},
		{api.Runner{Agent: "claude"}, "claude"}, // from an older server
	} {
		if got := agentAndSandbox(tc.r); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.r, got, tc.want)
		}
	}
}

type namedSandbox string

func (n namedSandbox) Name() string { return string(n) }
func (namedSandbox) Run(context.Context, sandbox.Spec, io.Writer, io.Writer) error {
	return nil
}

func TestDescribeMode(t *testing.T) {
	describe := func(a agents.Agent, sb sandbox.Sandbox, trust, unsafe bool) string {
		var out bytes.Buffer
		var none error
		if sb == nil {
			none = fmt.Errorf("%w: bubblewrap isn't installed (install the bubblewrap package)", sandbox.ErrUnavailable)
		}
		describeMode(&out, a, sb, none, trust, unsafe)
		return out.String()
	}
	claude := &agents.Claude{}

	got := describe(claude, namedSandbox("seatbelt"), true, true)
	contains(t, got, "sandbox: seatbelt. Every task runs in it: claude may run commands",
		"--trust-tasks changes nothing", "--unsafe-no-sandbox changes nothing")

	got = describe(claude, nil, false, false)
	contains(t, got, "no sandbox (bubblewrap isn't installed (install the bubblewrap package))",
		"claude may read and edit files in the task's clone", "tasks from public groups are refused")
	if strings.Contains(got, "UNSAFE") {
		t.Errorf("warned without the flag:\n%s", got)
	}

	got = describe(&agents.Claude{Trust: true}, nil, true, true)
	contains(t, got, "⚠ UNSAFE: --unsafe-no-sandbox", "with --trust-tasks it runs any command", "claude may run any command as you")

	contains(t, describe(&agents.Fake{}, namedSandbox("seatbelt"), false, false), "the fake agent only pretends")
}
