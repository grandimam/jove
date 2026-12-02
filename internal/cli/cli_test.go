package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/server"
	"jove.run/jove/internal/store"
)

// cli runs jove commands against a fresh in-memory server.
type cli struct {
	t     *testing.T
	url   string
	store *store.Store
}

func newCLI(t *testing.T) *cli {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	dev, err := st.EnsureUser(ctx, "dev")
	if err != nil {
		t.Fatal(err)
	}
	api := server.New(server.Config{Store: st, DevUser: dev, Version: "test", Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // never touch the real ~/.config
	t.Setenv("JOVE_SERVER", "")
	t.Setenv("JOVE_TOKEN", "")
	go api.Run(ctx)
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	t.Cleanup(api.Stop)
	t.Setenv("JOVE_PROJECT", "")
	return &cli{t: t, url: srv.URL, store: st}
}

func (c *cli) run(args ...string) (string, error) {
	root := NewRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetIn(strings.NewReader("spec from stdin\n"))
	root.SetArgs(append([]string{"--server", c.url}, args...))
	err := root.ExecuteContext(context.Background())
	return out.String(), err
}

func (c *cli) ok(args ...string) string {
	c.t.Helper()
	out, err := c.run(args...)
	if err != nil {
		c.t.Fatalf("jove %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func contains(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("output missing %q:\n%s", w, out)
		}
	}
}

func TestWalkthrough(t *testing.T) {
	c := newCLI(t)

	contains(t, c.ok("group", "list"), "not in any groups")
	contains(t, c.ok("group", "create", "weekend-hackers", "--name", "Weekend Hackers"), "✓ created group weekend-hackers")
	contains(t, c.ok("group", "list"), "weekend-hackers", "Weekend Hackers", "owner")

	contains(t, c.ok("project", "create", "weekend-hackers/recipe-app", "--repo", "https://github.com/weekend-hackers/recipe-app"),
		"✓ created project weekend-hackers/recipe-app")
	contains(t, c.ok("project", "list"), "weekend-hackers/recipe-app", "https://github.com/weekend-hackers/recipe-app")

	p := "weekend-hackers/recipe-app"
	contains(t, c.ok("task", "add", "Add search by ingredient", "-p", p, "--tag", "backend,hard"), "✓ queued "+p+"#1")
	c.ok("task", "add", "Write tests for auth", "-p", p, "-t", "tests", "--spec-file", "-")
	c.ok("task", "add", "Fix login crash", "-p", p, "--priority", "high")

	t.Setenv("JOVE_PROJECT", p) // the project flag falls back to the env var
	contains(t, c.ok("task", "list"), "Add search by ingredient", "backend,hard", "high")
	contains(t, c.ok("task", "show", "2"), p+"#2", "spec from stdin", "task.created")
	contains(t, c.ok("task", "cancel", p+"#2"), "✓ canceled "+p+"#2")

	board := c.ok("board")
	contains(t, board, "QUEUED (2)", "RUNNING (0)", "#3 ↑ Fix login crash", "also: 1 canceled", "runners: none yet")
	if strings.Index(board, "#3") > strings.Index(board, "#1 ") {
		t.Errorf("high priority #3 should be listed before #1:\n%s", board)
	}

	var tasks []api.Task
	if err := json.Unmarshal([]byte(c.ok("--json", "task", "list")), &tasks); err != nil || len(tasks) != 3 {
		t.Fatalf("--json task list = %v, %v", tasks, err)
	}

	// A runner works through the queue: high priority #3 first, then #1.
	out := c.ok("runner", "start", "--name", "laptop", "--fake-duration", "20ms", "--max-tasks", "2")
	contains(t, out, "✓ runner dev/laptop is up", "→ claimed "+p+"#3", "✓ done "+p+"#1", "finished 2 task(s)")
	if strings.Index(out, "#3") > strings.Index(out, p+"#1") {
		t.Errorf("runner should take high-priority #3 first:\n%s", out)
	}
	contains(t, c.ok("board"), "DONE (2)", "runners: 1 online · dev/laptop (idle)")
	contains(t, c.ok("runner", "list"), "dev/laptop", "fake", "● idle", p)
	contains(t, c.ok("task", "show", "1"), "attempts", "#1  dev/laptop  succeeded", "dev/laptop  task.claimed")

	// A failure, then a retry.
	c.ok("task", "add", "Impossible", "-p", p)
	contains(t, c.ok("runner", "start", "--name", "laptop", "--fake-duration", "10ms", "--fake-fail-rate", "1", "--max-tasks", "1"), "✗ failed "+p+"#4")
	contains(t, c.ok("task", "retry", "4"), "✓ queued "+p+"#4 again")
}

func TestBoardShowsWhoIsRunningWhat(t *testing.T) {
	tasks := []api.Task{{Number: 7, Title: "Busy work", Status: api.StatusRunning, Runner: "ben/macbook", Priority: api.PriorityNormal}}
	runners := []api.Runner{
		{Name: "ben/macbook", Online: true, Current: "g/p#7"},
		{Name: "chen/pc", Online: true},
		{Name: "dana/old", Online: false},
	}
	var out bytes.Buffer
	renderBoard(&out, "g/p", tasks, runners, 120)
	contains(t, out.String(), "#7 Busy work", "↳ ben/macbook", "runners: 2 online · ben/macbook (on #7) · chen/pc (idle) · dana/old (offline)")
}

func TestErrors(t *testing.T) {
	c := newCLI(t)

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"task", "list"}, "which project?"},
		{[]string{"task", "list", "-p", "noslash"}, "owner/project"},
		{[]string{"task", "list", "-p", "ghost/town"}, `no user or group named "ghost"`},
		{[]string{"group", "create", "Has Spaces"}, "must be lowercase"},
		{[]string{"task", "show", "abc", "-p", "a/b"}, "not a task number"},
		{[]string{"task", "add", "x", "-p", "a/b", "--spec", "s", "--spec-file", "f"}, "not both"},
		{[]string{"runner", "start"}, "which projects"},
		{[]string{"runner", "start", "-p", "a/b", "--agent", "gpt"}, "unknown agent"},
	} {
		_, err := c.run(tc.args...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("jove %s: err = %v, want %q", strings.Join(tc.args, " "), err, tc.want)
		}
	}

	root := NewRoot()
	root.SetArgs([]string{"--server", "http://127.0.0.1:1", "group", "list"})
	root.SetOut(io.Discard)
	err := root.ExecuteContext(context.Background())
	if err == nil || !strings.Contains(describe(err), "start one with `jove server`") {
		t.Errorf("unreachable server: %v", err)
	}
}

func TestBoardOverflowAndTruncation(t *testing.T) {
	var tasks []api.Task
	for i := 1; i <= 20; i++ {
		tasks = append(tasks, api.Task{Number: int64(i), Title: "A rather long task title that will not fit", Status: api.StatusQueued, Priority: api.PriorityNormal, UpdatedAt: time.Now()})
	}
	var out bytes.Buffer
	renderBoard(&out, "g/p", tasks, nil, 80)
	s := out.String()
	contains(t, s, "QUEUED (20)", "… +6 more", "#14 ", "…")
	if strings.Contains(s, "#15 ") {
		t.Errorf("row 15 should be folded into the overflow line:\n%s", s)
	}
	for _, line := range strings.Split(s, "\n") {
		if n := len([]rune(line)); n > 80 {
			t.Errorf("line is %d wide: %q", n, line)
		}
	}
}

func TestLogin(t *testing.T) {
	c := newCLI(t)
	out := &lockedBuffer{}
	done := make(chan error, 1)
	go func() {
		root := NewRoot()
		root.SetOut(out)
		root.SetErr(out)
		root.SetArgs([]string{"--server", c.url, "login", "--no-browser"})
		done <- root.ExecuteContext(context.Background())
	}()

	var code string
	for deadline := time.Now().Add(5 * time.Second); code == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, after, ok := strings.Cut(out.String(), "code: "); ok {
			code = strings.TrimSpace(strings.SplitN(after, "\n", 2)[0])
		}
	}
	if code == "" {
		t.Fatalf("login never printed a code:\n%s", out)
	}
	// In dev mode, approving acts as the dev user.
	resp, err := http.Post(c.url+"/v1/auth/device/"+code+"/approve", "application/json", nil)
	if err != nil || resp.StatusCode != 204 {
		t.Fatalf("approve: %v %v", resp, err)
	}
	if err := <-done; err != nil {
		t.Fatalf("login: %v\n%s", err, out)
	}
	contains(t, out.String(), "Open this page", "/activate", "✓ Signed in to "+c.url+" as dev")

	cfg, err := loadConfig()
	if err != nil || !strings.HasPrefix(cfg.Token, "jt_") || cfg.Server != c.url {
		t.Fatalf("saved config = %+v, %v", cfg, err)
	}
	// Later commands find the server and token without flags.
	root := NewRoot()
	var whoami bytes.Buffer
	root.SetOut(&whoami)
	root.SetArgs([]string{"whoami"})
	if err := root.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	contains(t, whoami.String(), "dev on "+c.url)

	contains(t, c.ok("logout"), "✓ Signed out of "+c.url)
	if cfg, _ := loadConfig(); cfg.Token != "" {
		t.Fatalf("token kept after logout: %+v", cfg)
	}
}

// With --json, login prints where to approve the code and then who signed
// in, one JSON object per line, for the desktop app to read.
func TestLoginJSON(t *testing.T) {
	c := newCLI(t)
	out := &lockedBuffer{}
	done := make(chan error, 1)
	go func() {
		root := NewRoot()
		root.SetOut(out)
		root.SetErr(out)
		root.SetArgs([]string{"--server", c.url, "--json", "login", "--no-browser"})
		done <- root.ExecuteContext(context.Background())
	}()

	var pending loginPending
	for deadline := time.Now().Add(5 * time.Second); pending.UserCode == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if line, _, ok := strings.Cut(out.String(), "\n"); ok {
			if err := json.Unmarshal([]byte(line), &pending); err != nil {
				t.Fatalf("first line isn't JSON: %v\n%s", err, out)
			}
		}
	}
	if pending.UserCode == "" || !strings.HasSuffix(pending.VerificationURIComplete, "/activate?code="+pending.UserCode) {
		t.Fatalf("pending = %+v\n%s", pending, out)
	}
	if strings.Contains(out.String(), "device_code") {
		t.Fatalf("login printed the device code:\n%s", out)
	}
	resp, err := http.Post(c.url+"/v1/auth/device/"+pending.UserCode+"/approve", "application/json", nil)
	if err != nil || resp.StatusCode != 204 {
		t.Fatalf("approve: %v %v", resp, err)
	}
	if err := <-done; err != nil {
		t.Fatalf("login: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	var finished loginDone
	if len(lines) != 2 || json.Unmarshal([]byte(lines[1]), &finished) != nil || finished != (loginDone{Server: c.url, Handle: "dev"}) {
		t.Fatalf("output = %q", lines)
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// jove runs only on this computer: the server refuses to listen anywhere
// but a loopback address, before it opens the database.
func TestServerListensOnlyOnLoopback(t *testing.T) {
	db := filepath.Join(t.TempDir(), "jove.db")
	root := NewRoot()
	root.SetArgs([]string{"server", "--addr", "0.0.0.0:0", "--db", db})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	err := root.ExecuteContext(context.Background())
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("server on 0.0.0.0: %v", err)
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Errorf("the database was created anyway: %v", err)
	}
}
