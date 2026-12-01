package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/runner/agents"
)

// With a sandbox (Config.Sandbox), every task of a real agent runs in it,
// the member's own included: one code path is easier to trust, and it costs
// little. Each attempt gets a task directory holding the clone and an empty
// scratch home next to it, outside the clone, so nothing the agent leaves in
// its home reaches the pull request. See docs/sandbox.md.
//
// Without one, real agents keep their restricted modes (or, with
// --trust-tasks, their trusted ones), and tasks from public groups are
// refused unless the member started the runner with --unsafe-no-sandbox.

var errPublicNoSandbox = errors.New("this task is from a public group, where anyone who joins can write tasks, and this runner has no sandbox to run it in, so it didn't run it. " +
	"Runners on macOS, or on Linux with bubblewrap installed, run tasks in a sandbox")

// sandboxed reports whether this runner's agent runs its tasks in the
// sandbox. The fake agent runs nothing that needs one.
func (r *runner) sandboxed() bool {
	_, ok := r.Agent.(agents.Sandboxed)
	return ok && r.Sandbox != nil
}

// guard decides whether the runner may work on a claim, and warns on every
// task it runs without a sandbox because of --unsafe-no-sandbox.
func (r *runner) guard(c api.Claim) error {
	if !r.Agent.NeedsRepo() || r.sandboxed() {
		return nil
	}
	if r.UnsafeNoSandbox {
		r.say("  ⚠ UNSAFE: no sandbox (--unsafe-no-sandbox). %s works on this task as you, held back only by its own mode", r.Agent.Name())
		if c.Public {
			r.say("  ⚠ the task is from a public group: anyone who joins it can write tasks that drive your agent")
		}
		return nil
	}
	if c.Public {
		return errPublicNoSandbox
	}
	return nil
}

// taskDir is where a sandboxed attempt keeps its files: clone/ and home/.
func (r *runner) taskDir(c api.Claim) (string, error) {
	if err := privateDir(r.WorkRoot); err != nil {
		return "", err
	}
	dir := filepath.Join(r.WorkRoot, workdirName(c))
	if err := removeAll(dir); err != nil { // left over from an earlier run
		return "", fmt.Errorf("couldn't clear %s for the task: %w", dir, err)
	}
	return dir, nil
}

// box gets the sandbox ready for an attempt whose task directory is dir:
// an empty scratch home, and the hooks that report refused hosts and the
// agent's login strings.
func (r *runner) box(dir string, secrets *secretSet) (*agents.Box, error) {
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		return nil, fmt.Errorf("couldn't create the task's scratch home: %w", err)
	}
	var mu sync.Mutex
	seen := map[string]bool{}
	return &agents.Box{
		Sandbox: r.Sandbox,
		Home:    home,
		Hidden:  []string{r.WorkRoot}, // other attempts' files
		OnDenied: func(target string) {
			mu.Lock()
			first := !seen[target]
			seen[target] = true
			mu.Unlock()
			if first {
				r.say("  sandbox: blocked a connection to %s, which isn't on %s's list of allowed hosts", target, r.Agent.Name())
			}
		},
		Secret: func(s string) { secrets.add(s, "the agent's login") },
	}, nil
}

// cleanupTask removes a sandboxed attempt's task directory, unless asked to
// keep it.
func (r *runner) cleanupTask(dir string) {
	if r.KeepWorkdir {
		r.say("  kept the task's clone and scratch home in %s", dir)
		return
	}
	if err := removeAll(dir); err != nil {
		r.say("  couldn't remove %s: %v", dir, err)
	}
}

// sandboxNote tells a sandboxed agent what it's working in, so it doesn't
// waste the task on what can't work.
const sandboxNote = `- You're in a sandbox. You can run commands, but you can write only in this directory and your home directory (an empty scratch directory), the repository's .git directory is read-only, and the network reaches only your own API.
`

// sayRedacted is say for the agent's own output, which could echo its
// login: known secrets and anything that looks like a credential are hidden.
func (r *runner) sayRedacted(secrets *secretSet) func(format string, args ...any) {
	return func(format string, args ...any) {
		r.say("%s", secrets.redact(fmt.Sprintf(format, args...)))
	}
}

// cloneFor clones the claim's repository for an attempt: into the work
// root as before, or for a sandboxed agent into a task directory with room
// for a scratch home. done removes what it made.
func (r *runner) cloneFor(ctx context.Context, c api.Claim) (ws *workspace, dir string, done func(), err error) {
	if !r.sandboxed() {
		if ws, err = clone(ctx, r.WorkRoot, workdirName(c), *c.Repo); err != nil {
			return nil, "", nil, err
		}
		return ws, "", func() { r.cleanup(ws) }, nil
	}
	if dir, err = r.taskDir(c); err != nil {
		return nil, "", nil, err
	}
	if ws, err = clone(ctx, dir, "clone", *c.Repo); err != nil {
		removeAll(dir)
		return nil, "", nil, err
	}
	return ws, dir, func() { r.cleanupTask(dir) }, nil
}
