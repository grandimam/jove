// Package agents adapts coding agents (Claude Code, Codex, ...) to the runner.
// Each agent runs on its owner's machine with its owner's own login.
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
	Run(ctx context.Context, task api.Task, log io.Writer) (Result, error)
}

type Result struct {
	Summary string
	PRURL   string // set when the work became a pull request
}

// Fake pretends to work. It exercises the whole runner loop without touching
// a repository or spending anyone's quota.
type Fake struct {
	Duration time.Duration // how long each task takes
	FailRate float64       // chance, from 0 to 1, that a task fails
}

func (f *Fake) Name() string { return "fake" }

var fakeSteps = []string{"reading the spec", "exploring the repo", "making changes", "running tests"}

func (f *Fake) Run(ctx context.Context, task api.Task, log io.Writer) (Result, error) {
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
	return Result{Summary: fmt.Sprintf("pretended to work on %q for %s", task.Title, f.Duration)}, nil
}
