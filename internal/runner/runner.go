// Package runner is the loop that runs on a member's machine: wait for a task,
// clone its repository, run the local agent there, keep the lease alive, and
// report what the agent changed.
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/client"
	"jove.run/jove/internal/runner/agents"
	"jove.run/jove/internal/sandbox"
)

type Config struct {
	Client   *client.Client // authenticated with the runner's token
	Agent    agents.Agent
	Out      io.Writer     // human-readable progress
	Wait     time.Duration // how long each poll may be held open (default 30s)
	MaxTasks int           // stop after this many tasks; 0 means no limit
	// WorkRoot is where each attempt's clone goes (default
	// DefaultWorkRoot()). A clone is removed when its attempt ends.
	WorkRoot string
	// KeepWorkdir leaves each clone in place after its attempt, for
	// debugging.
	KeepWorkdir bool
	// Sandbox, if set, runs every task of a real agent inside it, where the
	// agent may run commands but sees only the task (docs/sandbox.md). Nil
	// means this machine has none: real agents keep their own restricted
	// (or trusted) modes, and public groups' tasks are refused.
	Sandbox sandbox.Sandbox
	// UnsafeNoSandbox lets a runner without a sandbox work on public
	// groups' tasks anyway, with a warning on every task.
	UnsafeNoSandbox bool

	limits limits // what a result may carry; the api limits unless a test says otherwise
}

// ErrReplaced means the server no longer accepts this runner's token,
// usually because another runner registered with the same name.
var ErrReplaced = errors.New("the server rejected this runner's token; another runner with the same name probably started")

var (
	errCanceled  = errors.New("the task was canceled")
	errLeaseLost = errors.New("lost the lease")
	errNoRepo    = errors.New("this project has no repository connected; an owner can connect one in the project's settings")
)

// How long a report may take, per try. A result can carry up to
// api.MaxCompleteBytes of changes, so it gets much longer than the rest.
const (
	reportTimeout   = 10 * time.Second
	completeTimeout = 5 * time.Minute
)

// Run works on tasks until ctx is done. When ctx ends mid-task, the task is
// handed back to the queue.
func Run(ctx context.Context, cfg Config) error {
	if cfg.Wait <= 0 {
		cfg.Wait = 30 * time.Second
	}
	if cfg.WorkRoot == "" {
		cfg.WorkRoot = DefaultWorkRoot()
	}
	if abs, err := filepath.Abs(cfg.WorkRoot); err == nil {
		cfg.WorkRoot = abs // the sandbox wants absolute paths
	}
	if cfg.limits == (limits{}) {
		cfg.limits = defaultLimits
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

	// Heartbeats start before anything else, so a slow clone doesn't cost
	// the lease, and go on until the result is in, however long a large
	// upload takes.
	taskCtx, cancel := context.WithCancelCause(ctx)
	beats := make(chan struct{})
	go func() {
		defer close(beats)
		r.heartbeat(taskCtx, cancel, c)
	}()
	defer func() {
		cancel(nil)
		<-beats
	}()

	req, err := r.attempt(taskCtx, c)
	cause := context.Cause(taskCtx)

	took := time.Since(start).Round(100 * time.Millisecond)
	switch {
	case errors.Is(cause, errCanceled):
		r.say("✗ %s was canceled; stopped working on it", ref)
	case errors.Is(cause, errLeaseLost):
		r.say("✗ lost the lease on %s; it's back in the queue for another runner", ref)
	case ctx.Err() != nil && err != nil: // shutting down mid-task
		r.report(ref, "release", reportTimeout, func(ctx context.Context) error {
			_, err := r.Client.ReleaseAttempt(ctx, c.AttemptID, api.ReleaseRequest{Reason: "runner shutting down"})
			return err
		})
		r.say("↩ handed %s back to the queue", ref)
	case err != nil:
		if r.report(ref, "failure", reportTimeout, func(ctx context.Context) error {
			_, err := r.Client.FailAttempt(ctx, c.AttemptID, api.FailRequest{Error: err.Error()})
			return err
		}) {
			r.say("✗ failed %s after %s: %v", ref, took, err)
		}
	default:
		if r.report(ref, "result", completeTimeout, func(ctx context.Context) error {
			_, err := r.Client.CompleteAttempt(ctx, c.AttemptID, req)
			return err
		}) {
			r.say("✓ done %s in %s", ref, took)
		}
	}
}

// attempt does the work for a claim: clone the project's repository if it
// has one, run the agent there (in the sandbox, if this machine has one),
// and collect what the agent changed. Neither the result nor the error
// carries the agent's login or anything that looks like a credential.
func (r *runner) attempt(ctx context.Context, c api.Claim) (_ api.CompleteRequest, err error) {
	if c.Repo == nil && r.Agent.NeedsRepo() {
		return api.CompleteRequest{}, errNoRepo
	}
	if err := r.guard(c); err != nil {
		return api.CompleteRequest{}, err
	}
	secrets := newSecrets(c)
	defer func() { err = secrets.redactError(err) }()
	job := agents.Job{Task: c.Task, Prompt: prompt(c.Task, c.Repo, c.Feedback)}
	var ws *workspace
	if c.Repo != nil {
		branch := c.Repo.DefaultBranch
		if branch == "" {
			branch = "default branch"
		}
		r.say("  cloning %s (%s)", c.Repo.FullName, branch)
		var dir string
		var done func()
		if ws, dir, done, err = r.cloneFor(ctx, c); err != nil {
			return api.CompleteRequest{}, err
		}
		defer done()
		r.say("  cloned %s at %.12s into %s", c.Repo.FullName, ws.baseSHA, ws.dir)
		job.Dir, job.Repo = ws.dir, c.Repo.FullName
		if dir != "" {
			if job.Box, err = r.box(dir, secrets); err != nil {
				return api.CompleteRequest{}, err
			}
			job.Prompt += sandboxNote
			r.say("  running %s in the %s sandbox", r.Agent.Name(), r.Sandbox.Name())
		}
	}

	log := &prefixWriter{say: r.sayRedacted(secrets), prefix: "  " + r.Agent.Name() + ": "}
	res, err := r.Agent.Run(ctx, job, log)
	log.flush()
	if err != nil {
		return api.CompleteRequest{}, err
	}
	req := api.CompleteRequest{Summary: res.Summary}
	if ws == nil {
		return req, nil
	}

	got, err := ws.collect(ctx, r.limits)
	if err != nil {
		return api.CompleteRequest{}, err
	}
	if got.fixed {
		r.say("  the agent had changed the clone's git config; put it back before reading its changes")
	}
	if len(got.left) > 0 {
		left := strings.Join(got.left, ", ")
		r.say("  left out what jove can't send yet: %s", left)
		req.Summary = strings.TrimSpace(req.Summary + "\n\njove left out changes it can't send yet: " + left + ".")
	}
	req.Changes = got.changes
	if err := checkSecrets(ctx, ws, req, secrets); err != nil {
		return api.CompleteRequest{}, err
	}
	b, err := json.Marshal(req)
	if err != nil {
		return api.CompleteRequest{}, fmt.Errorf("couldn't encode the result: %w", err)
	}
	if len(b) > r.limits.total {
		return api.CompleteRequest{}, fmt.Errorf("the changes come to %s with their diff, and jove can send at most %s at once. Split the task into smaller ones", size(len(b)), size(r.limits.total))
	}
	if n := len(got.changes.Files); n == 0 {
		r.say("  the agent didn't change any files")
	} else {
		r.say("  collected changes to %d file(s)", n)
	}
	return req, nil
}

// cleanup removes an attempt's clone, unless asked to keep it.
func (r *runner) cleanup(ws *workspace) {
	if r.KeepWorkdir {
		r.say("  kept the clone at %s", ws.dir)
		return
	}
	if err := removeAll(ws.dir); err != nil {
		r.say("  couldn't remove the clone at %s: %v", ws.dir, err)
	}
}

// removeAll removes dir even if the agent made parts of it read-only.
func removeAll(dir string) error {
	if os.RemoveAll(dir) == nil {
		return nil
	}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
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

// report sends a result, giving each try up to timeout and retrying briefly
// if the server is unreachable. It returns whether the server accepted it.
func (r *runner) report(ref, what string, timeout time.Duration, send func(context.Context) error) bool {
	var err error
	for i := 0; i < 5; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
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

// prefixWriter turns an agent's output into indented progress lines. It's
// safe to write to from more than one goroutine.
type prefixWriter struct {
	say    func(format string, args ...any)
	prefix string
	mu     sync.Mutex
	buf    []byte
}

func (w *prefixWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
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

// flush writes out a last line that didn't end in a newline.
func (w *prefixWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.say("%s%s", w.prefix, w.buf)
		w.buf = nil
	}
}
