package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jove.run/jove/internal/api"
)

// stubScript stands in for an agent's command line. It records how it was
// run (arguments, directory, prompt, environment), writes Codex's final
// message where asked, and prints canned output.
const stubScript = `#!/bin/sh
d="$STUB_DIR"
pwd -P > "$d/cwd"
: > "$d/args"
for a in "$@"; do printf '%s\n' "$a" >> "$d/args"; done
cat > "$d/stdin"
env > "$d/env"
prev=""
for a in "$@"; do
  if [ "$prev" = "--output-last-message" ]; then
    printf '%s' "$a" > "$d/last-path"
    if [ -f "$d/last" ]; then cp "$d/last" "$a"; fi
  fi
  prev="$a"
done
if [ -f "$d/stderr" ]; then cat "$d/stderr" >&2; fi
if [ -f "$d/out" ]; then cat "$d/out"; fi
if [ -f "$d/sleep" ]; then sleep "$(cat "$d/sleep")"; fi
exit "${STUB_EXIT:-0}"
`

// stub installs the stub as name on PATH and returns the directory where
// it records things.
type stub struct {
	t   *testing.T
	dir string
}

func newStub(t *testing.T, name string) *stub {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, name), []byte(stubScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	s := &stub{t: t, dir: t.TempDir()}
	t.Setenv("STUB_DIR", s.dir)
	t.Setenv("STUB_EXIT", "0")
	t.Setenv("JOVE_TOKEN", "jt_secret") // must not reach the agent
	return s
}

func (s *stub) set(name, content string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, name), []byte(content), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func (s *stub) get(name string) string {
	s.t.Helper()
	b, err := os.ReadFile(filepath.Join(s.dir, name))
	if err != nil {
		s.t.Fatal(err)
	}
	return string(b)
}

func (s *stub) args() []string { return strings.Split(strings.TrimSuffix(s.get("args"), "\n"), "\n") }

func (s *stub) env(key string) (string, bool) {
	for _, line := range strings.Split(s.get("env"), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok && k == key {
			return v, true
		}
	}
	return "", false
}

func newJob(t *testing.T) Job {
	return Job{
		Task:   api.Task{Project: "g/p", Number: 1, Title: "Add search"},
		Prompt: "Task: Add search\n\n-starts with a dash, like a flag would\n",
		Dir:    t.TempDir(),
		Repo:   "g/p",
	}
}

// run runs agent on a new job with stub output out, checking the things
// every adapter must do: run in the clone, take the prompt on standard
// input, and keep jove's variables to itself.
func run(t *testing.T, s *stub, agent Agent, out string) (Job, Result, string, error) {
	t.Helper()
	s.set("out", out)
	job := newJob(t)
	var log bytes.Buffer
	res, err := agent.Run(context.Background(), job, &log)
	if got := s.get("stdin"); got != job.Prompt {
		t.Errorf("stdin = %q, want the prompt %q", got, job.Prompt)
	}
	want, _ := filepath.EvalSymlinks(job.Dir)
	if got := strings.TrimSpace(s.get("cwd")); got != want {
		t.Errorf("ran in %s, want %s", got, want)
	}
	if _, ok := s.env("JOVE_TOKEN"); ok {
		t.Error("JOVE_TOKEN reached the agent")
	}
	return job, res, log.String(), err
}

func logHas(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
}

func sameArgs(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("args:\n got %q\nwant %q", got, want)
	}
}

const claudeOut = `{"type":"system","subtype":"init","cwd":"/x","session_id":"s1","model":"claude-test","tools":["Read","Edit","Write"]}
{"type":"assistant","message":{"content":[{"type":"text","text":"Looking at the recipes page."},{"type":"tool_use","id":"t1","name":"Edit","input":{"file_path":"src/app.go","old_string":"a","new_string":"b"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":"File has not been read yet."}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t2","name":"Read","input":{"file_path":"src/app.go"}},{"type":"tool_use","id":"t3","name":"TodoWrite","input":{"todos":[]}}]}}
{"type":"assistant","message":{"content":[{"type":"text","text":"Added search by ingredient."}]}}
{"type":"result","subtype":"success","is_error":false,"duration_ms":1200,"num_turns":4,"result":"Added search by ingredient.\nUpdated the tests.","total_cost_usd":0.0123}
`

func TestClaude(t *testing.T) {
	s := newStub(t, "claude")
	t.Setenv("CLAUDECODE", "1") // as inside a Claude Code session
	_, res, log, err := run(t, s, &Claude{}, claudeOut)
	if err != nil {
		t.Fatal(err)
	}
	sameArgs(t, s.args(), []string{"--print", "--output-format", "stream-json", "--verbose", "--strict-mcp-config",
		"--restricted", "--permission-mode", "acceptEdits", "--permission-prompts", "none"})
	if res.Summary != "Added search by ingredient.\nUpdated the tests." {
		t.Errorf("summary = %q", res.Summary)
	}
	logHas(t, log, "started · model claude-test\n", "Looking at the recipes page.\n", "→ Edit src/app.go\n",
		"  ✗ File has not been read yet.\n", "→ Read src/app.go\n", "→ TodoWrite\n", "finished · 4 turn(s) · $0.01\n")
	if _, ok := s.env("CLAUDECODE"); ok {
		t.Error("CLAUDECODE should be unset for claude")
	}
}

func TestClaudeTrusted(t *testing.T) {
	s := newStub(t, "claude")
	if _, _, _, err := run(t, s, &Claude{Trust: true}, claudeOut); err != nil {
		t.Fatal(err)
	}
	sameArgs(t, s.args(), []string{"--print", "--output-format", "stream-json", "--verbose", "--strict-mcp-config", "--dangerously-skip-permissions"})
}

func TestClaudeFailures(t *testing.T) {
	s := newStub(t, "claude")
	t.Setenv("STUB_EXIT", "1")
	_, _, _, err := run(t, s, &Claude{}, `{"type":"result","subtype":"error_during_execution","is_error":true,"num_turns":0,"errors":["API Error: 401 invalid credentials"]}`+"\n")
	if err == nil || err.Error() != "claude failed: API Error: 401 invalid credentials" {
		t.Errorf("reported error: %v", err)
	}

	s.set("stderr", "error: unknown option '--restricted'\n")
	_, _, log, err := run(t, s, &Claude{}, "")
	if err == nil || !strings.Contains(err.Error(), "claude failed (exit status 1): error: unknown option '--restricted'") {
		t.Errorf("stderr only: %v", err)
	}
	logHas(t, log, "error: unknown option '--restricted'\n")

	t.Setenv("STUB_EXIT", "0")
	os.Remove(filepath.Join(s.dir, "stderr"))
	_, _, _, err = run(t, s, &Claude{}, `{"type":"result","subtype":"error_max_turns","is_error":true,"num_turns":50}`+"\n")
	if err == nil || err.Error() != "claude failed: error max turns" {
		t.Errorf("max turns: %v", err)
	}

	_, _, _, err = run(t, s, &Claude{}, `{"type":"system","subtype":"init"}`+"\n")
	if err == nil || !strings.Contains(err.Error(), "stopped before finishing") {
		t.Errorf("no result: %v", err)
	}
}

const codexOut = `{"type":"thread.started","thread_id":"0199a213-81c0-7800-8aa1-bbab2a035a53"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_0","type":"reasoning","text":"**Finding the search code**\n\nLooking around."}}
{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"bash -lc 'rg search'","aggregated_output":"","exit_code":null,"status":"in_progress"}}
{"type":"item.completed","item":{"id":"item_1","type":"command_execution","command":"bash -lc 'rg search'","aggregated_output":"","exit_code":1,"status":"failed"}}
{"type":"item.completed","item":{"id":"item_2","type":"file_change","changes":[{"path":"src/search.go","kind":"add"},{"path":"README.md","kind":"update"},{"path":"old.go","kind":"delete"}],"status":"completed"}}
{"type":"item.completed","item":{"id":"item_3","type":"agent_message","text":"Added search."}}
{"type":"turn.completed","usage":{"input_tokens":1200,"cached_input_tokens":0,"output_tokens":300}}
`

func TestCodex(t *testing.T) {
	s := newStub(t, "codex")
	s.set("last", "Added search by ingredient, from the final message.\n")
	job, res, log, err := run(t, s, &Codex{}, codexOut)
	if err != nil {
		t.Fatal(err)
	}
	last := s.get("last-path")
	if last == "" || strings.HasPrefix(last, job.Dir) {
		t.Errorf("final message file %q should be outside the clone", last)
	}
	if _, err := os.Stat(last); err == nil {
		t.Error("the final message file should be removed")
	}
	sameArgs(t, s.args(), []string{"exec", "--json", "--cd", job.Dir, "--output-last-message", last, "-c", `approval_policy="never"`,
		"--sandbox", "workspace-write", "-c", "sandbox_workspace_write.network_access=false", "-"})
	if res.Summary != "Added search by ingredient, from the final message." {
		t.Errorf("summary = %q", res.Summary)
	}
	logHas(t, log, "thinking: Finding the search code\n", "$ bash -lc 'rg search'\n", "  exit status 1\n",
		"added src/search.go\n", "edited README.md\n", "deleted old.go\n", "Added search.\n", "finished · 1200 tokens in, 300 out\n")
}

func TestCodexTrusted(t *testing.T) {
	s := newStub(t, "codex")
	job, res, _, err := run(t, s, &Codex{Trust: true}, codexOut)
	if err != nil {
		t.Fatal(err)
	}
	sameArgs(t, s.args(), []string{"exec", "--json", "--cd", job.Dir, "--output-last-message", s.get("last-path"), "-c", `approval_policy="never"`,
		"--sandbox", "danger-full-access", "-"})
	if res.Summary != "Added search." { // no final message file: the last agent message
		t.Errorf("summary = %q", res.Summary)
	}
}

func TestCodexFailure(t *testing.T) {
	s := newStub(t, "codex")
	t.Setenv("STUB_EXIT", "1")
	_, _, log, err := run(t, s, &Codex{}, `{"type":"thread.started","thread_id":"x"}
{"type":"error","message":"Reconnecting... 1/5"}
{"type":"turn.failed","error":{"message":"You've hit your usage limit."}}
`)
	if err == nil || err.Error() != "codex failed: You've hit your usage limit." {
		t.Errorf("err = %v", err)
	}
	logHas(t, log, "error: Reconnecting... 1/5\n")
}

const opencodeOut = `{"type":"step_start","timestamp":1,"sessionID":"ses_1","part":{"type":"step-start"}}
{"type":"tool_use","timestamp":2,"sessionID":"ses_1","part":{"type":"tool","tool":"read","state":{"status":"completed","title":"src/app.go","input":{"filePath":"/clone/src/app.go"},"output":"..."}}}
{"type":"tool_use","timestamp":3,"sessionID":"ses_1","part":{"type":"tool","tool":"todowrite","state":{"status":"completed","title":"2 todos","input":{"todos":[]}}}}
! permission requested: bash (go test ./...); auto-rejecting
{"type":"tool_use","timestamp":4,"sessionID":"ses_1","part":{"type":"tool","tool":"bash","state":{"status":"error","input":{"command":"go test ./..."},"error":"The user rejected permission to use this specific tool call."}}}
{"type":"text","timestamp":5,"sessionID":"ses_1","part":{"type":"text","text":"Added search by ingredient.","time":{"start":1,"end":2}}}
{"type":"step_finish","timestamp":6,"sessionID":"ses_1","part":{"type":"step-finish","reason":"stop"}}
`

func TestOpencode(t *testing.T) {
	s := newStub(t, "opencode")
	job, res, log, err := run(t, s, &Opencode{}, opencodeOut)
	if err != nil {
		t.Fatal(err)
	}
	sameArgs(t, s.args(), []string{"run", "--format", "json", "--agent", "build", "--dir", job.Dir})
	if res.Summary != "Added search by ingredient." {
		t.Errorf("summary = %q", res.Summary)
	}
	logHas(t, log, "→ read /clone/src/app.go\n", "→ todowrite 2 todos\n", "! permission requested: bash (go test ./...); auto-rejecting\n",
		"  ✗ bash: The user rejected permission to use this specific tool call.\n", "Added search by ingredient.\n")
	checkOpencodeConfig(t, s, "deny")
}

func TestOpencodeTrusted(t *testing.T) {
	s := newStub(t, "opencode")
	if _, _, _, err := run(t, s, &Opencode{Trust: true}, opencodeOut); err != nil {
		t.Fatal(err)
	}
	checkOpencodeConfig(t, s, "allow")
}

func checkOpencodeConfig(t *testing.T, s *stub, bash string) {
	t.Helper()
	if v, _ := s.env("OPENCODE_DISABLE_PROJECT_CONFIG"); v != "1" {
		t.Errorf("OPENCODE_DISABLE_PROJECT_CONFIG = %q", v)
	}
	raw, _ := s.env("OPENCODE_CONFIG_CONTENT")
	var config struct {
		Permission map[string]string `json:"permission"`
		Agent      map[string]struct {
			Permission map[string]string `json:"permission"`
		} `json:"agent"`
	}
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		t.Fatalf("OPENCODE_CONFIG_CONTENT %q: %v", raw, err)
	}
	for _, perms := range []map[string]string{config.Permission, config.Agent["build"].Permission} {
		if perms["bash"] != bash || perms["webfetch"] != bash || perms["task"] != bash || perms["edit"] != "allow" {
			t.Errorf("permissions = %v, want bash %s", perms, bash)
		}
	}
}

func TestOpencodeFailure(t *testing.T) {
	s := newStub(t, "opencode")
	t.Setenv("STUB_EXIT", "1")
	_, _, _, err := run(t, s, &Opencode{}, `{"type":"error","timestamp":1,"sessionID":"ses_1","error":{"name":"ProviderAuthError","data":{"providerID":"anthropic","message":"No API key found for anthropic"}}}`+"\n")
	if err == nil || err.Error() != "opencode failed: No API key found for anthropic" {
		t.Errorf("err = %v", err)
	}
}

func TestStoppingAnAgent(t *testing.T) {
	s := newStub(t, "claude")
	s.set("sleep", "30")
	ctx, cancel := context.WithCancelCause(context.Background())
	stop := errors.New("the task was canceled")
	time.AfterFunc(200*time.Millisecond, func() { cancel(stop) })
	start := time.Now()
	_, err := (&Claude{}).Run(ctx, newJob(t), &bytes.Buffer{})
	if !errors.Is(err, stop) {
		t.Errorf("err = %v, want the cancel cause", err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %s to stop", took)
	}
}

func TestNotInstalled(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, name := range Real {
		a, ok := New(name, false)
		if !ok {
			t.Fatalf("New(%q) failed", name)
		}
		err := a.(Checker).Check()
		var missing *NotInstalledError
		if !errors.As(err, &missing) || !strings.Contains(err.Error(), `can't find "`+name+`" on your PATH`) || !strings.Contains(err.Error(), "--agent") {
			t.Errorf("%s: Check = %v", name, err)
		}
		if _, err := a.Run(context.Background(), newJob(t), &bytes.Buffer{}); !errors.As(err, &missing) {
			t.Errorf("%s: Run = %v", name, err)
		}
		if !a.NeedsRepo() {
			t.Errorf("%s should need a repository", name)
		}
	}
	if _, ok := New("gemini", false); ok {
		t.Error("New(gemini) should fail")
	}
}

func TestFakeNeedsNoRepository(t *testing.T) {
	f := &Fake{Duration: time.Millisecond}
	res, err := f.Run(context.Background(), Job{Task: api.Task{Title: "x"}}, &bytes.Buffer{})
	if err != nil || f.NeedsRepo() || !strings.Contains(res.Summary, "pretended") {
		t.Fatalf("res %+v, err %v", res, err)
	}
}
