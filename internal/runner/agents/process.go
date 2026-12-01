package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// waitDelay is how long an agent gets to exit after being told to stop, and
// how long its leftover child processes may hold its output open after it
// exits.
const waitDelay = 5 * time.Second

// command is one run of an agent's command line.
type command struct {
	agent string   // the agent's name, for messages
	bin   string   // the executable, looked up on PATH
	args  []string // never includes the prompt
	dir   string
	env   []string // added to the inherited environment, overriding it
	unset []string // inherited variables to leave out
	stdin string   // the prompt

	// box, if set, runs the agent in the task's sandbox instead, with
	// what prepare returns (once the program is found) in place of args,
	// env and unset.
	box     *Box
	prepare func() (*setup, error)
}

// run starts the command in its directory, feeds it the prompt on standard
// input, and hands each line of standard output to onLine. Standard error
// goes to log line by line, and its last lines explain a failure when the
// agent didn't. onLine and log may be called from different goroutines, so
// log must be safe for that (see syncLog).
//
// run returns once the agent has exited, or promptly after ctx is done, in
// which case it stops the agent and everything it started.
func (c command) run(ctx context.Context, log io.Writer, onLine func(line []byte)) (stderrTail string, err error) {
	path, err := exec.LookPath(c.bin)
	if err != nil {
		return "", notInstalled(c.agent, c.bin)
	}
	if c.box != nil {
		if path, err = filepath.Abs(path); err != nil {
			return "", err
		}
		return c.runBoxed(ctx, path, log, onLine)
	}
	cmd := exec.CommandContext(ctx, path, c.args...)
	cmd.Dir = c.dir
	cmd.Env = childEnv(c.env, c.unset)
	cmd.Stdin = strings.NewReader(c.stdin)
	stdout := &lineWriter{line: onLine}
	stderr := &tailWriter{log: log}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = waitDelay
	setProcessGroup(cmd)

	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("couldn't start %s: %w", c.agent, err)
	}
	err = cmd.Wait()
	killProcessGroup(cmd)
	stdout.flush()
	stderr.flush()
	if ctx.Err() != nil {
		return stderr.tail(), context.Cause(ctx)
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // it exited cleanly; something it started kept the output open
	}
	return stderr.tail(), err
}

// childEnv is this process's environment for an agent: without jove's own
// variables (a runner's agent has no business with your jove login), and
// with set added.
func childEnv(set, unset []string) []string {
	var env []string
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(key, "JOVE_") || contains(unset, key) {
			continue
		}
		env = append(env, kv)
	}
	return append(env, set...)
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// NotInstalledError means an agent's command line isn't on PATH.
type NotInstalledError struct {
	Agent, Bin string
}

func (e *NotInstalledError) Error() string {
	hint := map[string]string{
		"claude":   "Install Claude Code (https://docs.anthropic.com/en/docs/claude-code) and sign in with `claude`",
		"codex":    "Install Codex (https://github.com/openai/codex) and sign in with `codex login`",
		"opencode": "Install opencode (https://opencode.ai) and sign in with `opencode auth login`",
	}[e.Agent]
	if hint == "" {
		hint = "Install it"
	}
	return fmt.Sprintf("can't find %q on your PATH, so the %s agent can't run. %s, or choose another agent with --agent.", e.Bin, e.Agent, hint)
}

func notInstalled(agent, bin string) error { return &NotInstalledError{Agent: agent, Bin: bin} }

func lookPath(agent, bin string) error {
	if _, err := exec.LookPath(bin); err != nil {
		return notInstalled(agent, bin)
	}
	return nil
}

// failure explains why an agent's run failed: in the agent's own words when
// it gave any, else with the end of what it printed to standard error. An
// agent that never started (not installed, say) already has its own error.
func failure(agent string, err error, reported, stderrTail string) error {
	var exit *exec.ExitError
	switch {
	case err != nil && !errors.As(err, &exit):
		return err
	case reported != "":
		return fmt.Errorf("%s failed: %s", agent, reported)
	case err == nil:
		return fmt.Errorf("%s reported an error without saying what went wrong", agent)
	case stderrTail != "":
		return fmt.Errorf("%s failed (%v): %s", agent, err, stderrTail)
	}
	return fmt.Errorf("%s failed (%v) without saying why; try running it by hand in a clone of the repository to see what's wrong", agent, err)
}

// syncLog makes log safe to write from more than one goroutine.
func syncLog(log io.Writer) io.Writer { return &lockedWriter{w: log} }

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// lineWriter calls line for each complete line written to it.
type lineWriter struct {
	line func([]byte)
	buf  []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		w.line(bytes.TrimRight(w.buf[:i], "\r"))
		w.buf = w.buf[i+1:]
	}
}

func (w *lineWriter) flush() {
	if len(w.buf) > 0 {
		w.line(w.buf)
		w.buf = nil
	}
}

// tailWriter copies lines to log and remembers the last few.
type tailWriter struct {
	log   io.Writer
	buf   []byte
	lines []string
}

const tailLines = 8

func (w *tailWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		w.add(string(bytes.TrimRight(w.buf[:i], "\r")))
		w.buf = w.buf[i+1:]
	}
}

func (w *tailWriter) add(line string) {
	if strings.TrimSpace(line) == "" {
		return
	}
	fmt.Fprintln(w.log, line)
	w.lines = append(w.lines, short(line, 300))
	if len(w.lines) > tailLines {
		w.lines = w.lines[1:]
	}
}

func (w *tailWriter) flush() {
	if len(w.buf) > 0 {
		w.add(string(w.buf))
		w.buf = nil
	}
}

func (w *tailWriter) tail() string { return strings.Join(w.lines, " / ") }

// say writes a progress line for the person watching the runner.
func say(log io.Writer, format string, args ...any) {
	fmt.Fprintf(log, format+"\n", args...)
}

// sayText writes an agent's message, a line at a time, skipping blank lines.
func sayText(log io.Writer, text string) {
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if line = strings.TrimRight(line, " \t\r"); line != "" {
			fmt.Fprintln(log, line)
		}
	}
}

// short collapses s onto one line and cuts it to about n characters.
func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

// firstLine is the first non-blank line of s.
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) != "" {
			return line
		}
	}
	return ""
}

// toolTarget picks the most telling argument of a tool call for a progress
// line: the file it touches, the command it runs, what it searches for.
func toolTarget(input json.RawMessage) string {
	var args map[string]any
	if json.Unmarshal(input, &args) != nil {
		return ""
	}
	for _, key := range []string{"file_path", "filePath", "path", "notebook_path", "command", "pattern", "query", "url", "description"} {
		if s, ok := args[key].(string); ok && s != "" {
			return short(s, 120)
		}
	}
	return ""
}

// messageOf finds a human-readable message in a JSON error value, whatever
// shape the agent gave it: a string, {"message": ...}, {"data": {"message": ...}},
// or a list of those.
func messageOf(v json.RawMessage) string {
	var s string
	if json.Unmarshal(v, &s) == nil {
		return s
	}
	var list []json.RawMessage
	if json.Unmarshal(v, &list) == nil {
		var parts []string
		for _, item := range list {
			if m := messageOf(item); m != "" {
				parts = append(parts, m)
			}
		}
		return strings.Join(parts, "; ")
	}
	var obj struct {
		Message json.RawMessage `json:"message"`
		Data    json.RawMessage `json:"data"`
		Name    string          `json:"name"`
	}
	if json.Unmarshal(v, &obj) != nil {
		return ""
	}
	if m := messageOf(obj.Message); m != "" {
		return m
	}
	if m := messageOf(obj.Data); m != "" {
		return m
	}
	return obj.Name
}
