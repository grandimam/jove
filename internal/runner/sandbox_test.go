package runner

import (
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/runner/agents"
	"jove.run/jove/internal/sandbox"
)

// These tests run a stub agent (a shell script standing in for Claude Code)
// through the real runner and the real sandbox. They skip, saying why, when
// this machine has no sandbox. Nothing reads the real home directory: HOME
// points at a fake one with a decoy secret.

const decoyCanary = "jove-runner-decoy-7c1e9b"

// sandboxedAgent sets up a fake home with a decoy SSH key and Claude Code's
// login in the environment, installs script as claude the way the native
// installer does (a link on PATH to a versioned program), and returns the
// agent and the fake home.
func sandboxedAgent(t *testing.T, script string) (*agents.Claude, sandbox.Sandbox, string) {
	t.Helper()
	sb, err := sandbox.Detect()
	if errors.Is(err, sandbox.ErrUnavailable) {
		t.Skipf("skipping: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(t.TempDir(), "home")
	writeFile(t, filepath.Join(home, ".ssh", "id_ed25519"), decoyCanary+"\n", false)
	t.Setenv("HOME", home) // the real home stays out of it; the sandbox hides this one
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "sk-ant-oat01-StubToken-0123456789abcdefXYZ")
	t.Setenv("JOVE_TOKEN", "jt_the-runner-token-must-not-reach-the-agent")

	target := filepath.Join(home, ".local", "share", "claude", "versions", "9.9.9")
	script = strings.NewReplacer("$FAKE_HOME", home).Replace(script)
	writeFile(t, target, script, true)
	link := filepath.Join(home, ".local", "bin", "claude")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	return &agents.Claude{Bin: link}, sb, home
}

// claudeDone is the line Claude Code ends a successful run with.
const claudeDone = `echo '{"type":"result","subtype":"success","is_error":false,"num_turns":1,"result":"Edited README.md in the sandbox."}'`

func TestStubAgentRunsInTheSandbox(t *testing.T) {
	var hits atomic.Int32
	blocked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		io.WriteString(w, "the blocked server was reached")
	}))
	defer blocked.Close()
	addr := blocked.Listener.Addr().String()

	agent, sb, home := sandboxedAgent(t, `#!/bin/sh
cat > /dev/null
echo 'edited in the sandbox' > README.md
cat "$FAKE_HOME/.ssh/id_ed25519" 2>/dev/null && echo DECOY-READ
ls "$FAKE_HOME/.ssh" 2>/dev/null && echo DECOY-LISTED
echo pwned > "$FAKE_HOME/escaped.txt" 2>/dev/null && echo HOME-WRITTEN
echo 'curl evil' > .git/hooks/pre-commit 2>/dev/null && echo HOOK-WRITTEN
/usr/bin/curl -sf -m 5 -x "$http_proxy" http://`+addr+`/ && echo PROXY-REACHED
/usr/bin/curl -sf -m 5 --noproxy '*' http://`+addr+`/ && echo DIRECT-REACHED
echo "jove token: ${JOVE_TOKEN:-unset}"
echo "login: $CLAUDE_CODE_OAUTH_TOKEN"
echo "home: $HOME"
`+claudeDone+"\n")
	url, _ := newRemote(t, startFiles)
	root := t.TempDir()
	f, out := runOne(t, Config{Agent: agent, Sandbox: sb, WorkRoot: root}, claimFor(url))

	req := f.result(t)
	if req.Summary != "Edited README.md in the sandbox." {
		t.Errorf("summary = %q", req.Summary)
	}
	checkFiles(t, req.Changes.Files, []api.FileChange{{Path: "README.md", Mode: "100644", Content: b64("edited in the sandbox\n")}})

	for _, want := range []string{
		"running claude in the " + sb.Name() + " sandbox",
		"signed in with CLAUDE_CODE_OAUTH_TOKEN",
		"sandbox: blocked a connection to " + addr,
		"claude: jove token: unset",
		"claude: login: [redacted]",
		"claude: home: " + filepath.Join(root, "weekend-hackers-recipe-app-3-1", "home"),
		"✓ done " + proj + "#3",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output is missing %q:\n%s", want, out)
		}
	}
	for _, leak := range []string{decoyCanary, "DECOY-READ", "DECOY-LISTED", "HOME-WRITTEN", "HOOK-WRITTEN", "PROXY-REACHED", "DIRECT-REACHED", "blocked server was reached", "StubToken"} {
		if strings.Contains(out, leak) {
			t.Errorf("output shows %q:\n%s", leak, out)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the blocked server got %d requests", n)
	}
	if _, err := os.Lstat(filepath.Join(home, "escaped.txt")); err == nil {
		t.Error("the agent wrote to the home directory")
	}
	emptyDir(t, root)
}

func TestALoginInTheChangesIsNotSent(t *testing.T) {
	agent, sb, _ := sandboxedAgent(t, `#!/bin/sh
cat > /dev/null
mkdir -p notes
printf 'my token is %s\n' "$CLAUDE_CODE_OAUTH_TOKEN" > notes/leak.txt
`+claudeDone+"\n")
	url, _ := newRemote(t, startFiles)
	f, out := runOne(t, Config{Agent: agent, Sandbox: sb}, claimFor(url))
	got := f.failure(t)
	if !strings.Contains(got, "notes/leak.txt contains the agent's login") {
		t.Errorf("error = %q", got)
	}
	for _, s := range []string{got, out} {
		if strings.Contains(s, "StubToken") {
			t.Errorf("the token shows:\n%s", s)
		}
	}
}

func TestPublicTasksNeedASandbox(t *testing.T) {
	url, _ := newRemote(t, startFiles)
	c := claimFor(url)
	c.Public = true

	agent := &editor{t: t}
	f, out := runOne(t, Config{Agent: agent}, c)
	if got := f.failure(t); !strings.Contains(got, "public group") || !strings.Contains(got, "no sandbox") {
		t.Errorf("error = %q", got)
	}
	if len(agent.jobs) != 0 {
		t.Errorf("the agent ran:\n%s", out)
	}

	// --unsafe-no-sandbox takes it, loudly.
	agent = &editor{t: t}
	f, out = runOne(t, Config{Agent: agent, UnsafeNoSandbox: true}, c)
	f.result(t)
	for _, want := range []string{"⚠ UNSAFE: no sandbox (--unsafe-no-sandbox)", "⚠ the task is from a public group"} {
		if !strings.Contains(out, want) {
			t.Errorf("output is missing %q:\n%s", want, out)
		}
	}

	// Private tasks need no flag, though the flag still warns on each.
	f, out = runOne(t, Config{Agent: &editor{t: t}, UnsafeNoSandbox: true}, claimFor(url))
	f.result(t)
	if !strings.Contains(out, "⚠ UNSAFE") || strings.Contains(out, "public group") {
		t.Errorf("output:\n%s", out)
	}

	// The fake agent runs nothing, so it needs no sandbox.
	c.Repo = nil
	f, _ = runOne(t, Config{Agent: &agents.Fake{}}, c)
	f.result(t)
}

func TestTheRepositoryTokenIsRedacted(t *testing.T) {
	url, _ := newRemote(t, startFiles)
	c := claimFor(url)
	c.Repo.Token = "ghs_" + strings.Repeat("A1b2", 9)
	agent := &editor{t: t, do: func(dir string) error {
		return errors.New("the agent printed " + c.Repo.Token + " and " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+c.Repo.Token)))
	}}
	f, out := runOne(t, Config{Agent: agent}, c)
	got := f.failure(t)
	if strings.Contains(got, "A1b2") || strings.Contains(out, "A1b2") || !strings.Contains(got, "the agent printed [redacted] and [redacted]") {
		t.Errorf("error = %q\noutput:\n%s", got, out)
	}
}
