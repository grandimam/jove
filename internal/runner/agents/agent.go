// Package agents adapts coding agents (Claude Code, Codex, opencode) to the
// runner. Each agent runs on its owner's machine with its owner's own login,
// which never leaves that machine. In the task's sandbox the agent gets a
// copy of it (sandboxed.go, login.go); otherwise jove never reads it.
package agents

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"time"

	"jove.run/jove/internal/api"
)

// Agent does one task. Run must return promptly once ctx is done.
type Agent interface {
	Name() string
	// NeedsRepo reports whether the agent can only work in a clone of the
	// project's repository. Every real agent does; the fake one doesn't.
	NeedsRepo() bool
	Run(ctx context.Context, job Job, log io.Writer) (Result, error)
}

// Checker is an agent that can tell whether it's installed.
type Checker interface {
	Check() error
}

// Real lists the real agents, in the order the CLI offers them.
var Real = []string{"claude", "codex", "opencode"}

// New returns the real agent called name. With trust, the agent may run
// commands when it runs outside a sandbox; see each agent's documentation
// for exactly what that allows. In a sandbox (Job.Box) it always may.
func New(name string, trust bool) (Agent, bool) {
	switch name {
	case "claude":
		return &Claude{Trust: trust}, true
	case "codex":
		return &Codex{Trust: trust}, true
	case "opencode":
		return &Opencode{Trust: trust}, true
	}
	return nil, false
}

// Job is one task for an agent: what to do, and where.
type Job struct {
	Task api.Task
	// Prompt is the whole instruction for the agent, built by the runner
	// from the task's title and spec.
	Prompt string
	// Dir is a fresh clone of Repo for the agent to work in. It's empty
	// when the project has no repository, which only the fake agent allows.
	Dir  string
	Repo string // owner/name
	// Box, if set, runs a real agent in the task's sandbox, where it may run
	// commands whatever its Trust. Nil runs it directly, in its restricted
	// mode or, with Trust, its trusted one.
	Box *Box
}

// Result is what an agent reports when it finishes.
type Result struct {
	Summary string // what the agent changed, in its own words
}

// Fake pretends to work. It exercises the whole runner loop without changing
// a repository or spending anyone's quota.
type Fake struct {
	Duration time.Duration // how long each task takes
	FailRate float64       // chance, from 0 to 1, that a task fails
}

func (f *Fake) Name() string    { return "fake" }
func (f *Fake) NeedsRepo() bool { return false }

var fakeSteps = []string{"reading the spec", "exploring the repo", "making changes", "running tests"}

func (f *Fake) Run(ctx context.Context, job Job, log io.Writer) (Result, error) {
	step := f.Duration / time.Duration(len(fakeSteps))
	for _, s := range fakeSteps {
		fmt.Fprintln(log, s)
		select {
		case <-ctx.Done():
			return Result{}, context.Cause(ctx)
		case <-time.After(step):
		}
	}
	if f.FailRate > 0 && rand.Float64() < f.FailRate {
		return Result{}, errors.New("tests failed (simulated by the fake agent)")
	}
	return Result{Summary: fmt.Sprintf("pretended to work on %q for %s", job.Task.Title, f.Duration)}, nil
}
