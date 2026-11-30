// Package runner is the loop that runs on a member's machine: wait for a task,
// run it with the local agent, keep the lease alive, report the result.
package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"sync"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/client"
	"jove.run/jove/internal/runner/agents"
)

type Config struct {
	Client   *client.Client // authenticated with the runner's token
	Agent    agents.Agent
	Out      io.Writer     // human-readable progress
	Wait     time.Duration // how long each poll may be held open (default 30s)
	MaxTasks int           // stop after this many tasks; 0 means no limit
}

// ErrReplaced means the server no longer accepts this runner's token,
// usually because another runner registered with the same name.
var ErrReplaced = errors.New("the server rejected this runner's token; another runner with the same name probably started")

var (
	errCanceled  = errors.New("the task was canceled")
	errLeaseLost = errors.New("lost the lease")
)

// Run works on tasks until ctx is done. When ctx ends mid-task, the task is
// handed back to the queue.
func Run(ctx context.Context, cfg Config) error {
	if cfg.Wait <= 0 {
		cfg.Wait = 30 * time.Second
	}
	r := &runner{Config: cfg}
	backoff := time.Second
	finished := 0
	for ctx.Err() == nil {
		claim, ok, err := cfg.Client.NextTask(ctx, cfg.Wait)
		switch {
		case ctx.Err() != nil:
			return nil
		case client.HasCode(err, api.CodeSignInRequired):
			return err
		case isUnauthorized(err):
			return ErrReplaced
		case err != nil:
			delay := jitter(backoff)
			r.say("can't get work (%v); retrying in %s", err, delay.Round(100*time.Millisecond))
			if !sleep(ctx, delay) {
				return nil
			}
			backoff = min(backoff*2, 30*time.Second)
			continue
		}
		backoff = time.Second
		if !ok {
			continue
		}
		r.work(ctx, claim)
		finished++
		if cfg.MaxTasks > 0 && finished >= cfg.MaxTasks {
			r.say("finished %d task(s); stopping", finished)
			return nil
		}
	}
	return nil
}

type runner struct {
	Config
	mu sync.Mutex // serializes writes to Out
}

func (r *runner) say(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fmt.Fprintf(r.Out, "%s  %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
}

func (r *runner) work(ctx context.Context, c api.Claim) {
	ref := c.Task.Ref()
	r.say("→ claimed %s  %s  (attempt %d)", ref, c.Task.Title, c.Attempt)
	start := time.Now()

	taskCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	beats := make(chan struct{})
	go func() {
		defer close(beats)
		r.heartbeat(taskCtx, cancel, c)
	}()

	res, err := r.Agent.Run(taskCtx, c.Task, &prefixWriter{say: r.say, prefix: "  " + r.Agent.Name() + ": "})
	cause := context.Cause(taskCtx) // read before cancel(nil) overwrites "not canceled"
	cancel(nil)
	<-beats

	took := time.Since(start).Round(100 * time.Millisecond)
	switch {
	case errors.Is(cause, errCanceled):
		r.say("✗ %s was canceled; stopped working on it", ref)
	case errors.Is(cause, errLeaseLost):
		r.say("✗ lost the lease on %s; it's back in the queue for another runner", ref)
	case ctx.Err() != nil && err != nil: // shutting down mid-task
		r.report(ref, "release", func(ctx context.Context) error {
			_, err := r.Client.ReleaseAttempt(ctx, c.AttemptID, api.ReleaseRequest{Reason: "runner shutting down"})
			return err
		})
		r.say("↩ handed %s back to the queue", ref)
	case err != nil:
		if r.report(ref, "failure", func(ctx context.Context) error {
			_, err := r.Client.FailAttempt(ctx, c.AttemptID, api.FailRequest{Error: err.Error()})
			return err
		}) {
			r.say("✗ failed %s after %s: %v", ref, took, err)
		}
	default:
		if r.report(ref, "result", func(ctx context.Context) error {
			_, err := r.Client.CompleteAttempt(ctx, c.AttemptID, api.CompleteRequest{Summary: res.Summary, PRURL: res.PRURL})
			return err
		}) {
			r.say("✓ done %s in %s", ref, took)
		}
	}
}

// heartbeat keeps the lease alive until ctx is done. It cancels the task if
// the server says it was canceled or handed elsewhere, or if the server stays
// unreachable until the lease must have run out.
func (r *runner) heartbeat(ctx context.Context, cancel context.CancelCauseFunc, c api.Claim) {
	lease := time.Duration(c.LeaseMS) * time.Millisecond
	deadline := time.Now().Add(lease) // local clock: no skew with the server
	t := time.NewTicker(time.Duration(c.HeartbeatEveryMS) * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		_, err := r.Client.Heartbeat(ctx, c.AttemptID)
		switch {
		case err == nil:
			deadline = time.Now().Add(lease)
		case ctx.Err() != nil:
			return
		case client.HasCode(err, api.CodeCanceled):
			cancel(errCanceled)
			return
		case client.HasCode(err, api.CodeLeaseLost), client.HasCode(err, api.CodeNotFound), isUnauthorized(err):
			cancel(errLeaseLost)
			return
		case time.Now().After(deadline):
			cancel(errLeaseLost)
			return
		}
		// Otherwise the server is briefly unreachable; keep working and retry.
	}
}

// report sends a result, retrying briefly if the server is unreachable.
// It returns whether the server accepted it.
func (r *runner) report(ref, what string, send func(context.Context) error) bool {
	var err error
	for i := 0; i < 5; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err = send(ctx)
		cancel()
		var unreachable *client.UnreachableError
		if err == nil || !errors.As(err, &unreachable) {
			break
		}
		time.Sleep(time.Duration(i+1) * time.Second)
	}
	switch {
	case err == nil:
		return true
	case client.HasCode(err, api.CodeCanceled):
		r.say("✗ %s was canceled before the %s arrived", ref, what)
	case client.HasCode(err, api.CodeLeaseLost):
		r.say("✗ couldn't report the %s for %s: the lease had already run out", what, ref)
	default:
		r.say("✗ couldn't report the %s for %s: %v", what, ref, err)
	}
	return false
}

func isUnauthorized(err error) bool {
	var e *client.Error
	return errors.As(err, &e) && e.Status == http.StatusUnauthorized && e.Code == api.CodeUnauthorized
}

func jitter(d time.Duration) time.Duration {
	return d/2 + time.Duration(rand.Int63n(int64(d)))
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// prefixWriter turns an agent's output into indented progress lines.
type prefixWriter struct {
	say    func(format string, args ...any)
	prefix string
	buf    []byte
}

func (w *prefixWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		w.say("%s%s", w.prefix, w.buf[:i])
		w.buf = w.buf[i+1:]
	}
}
