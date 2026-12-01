package sandbox

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// These tests run real commands in the real sandbox. They skip, saying why,
// when this machine has none.

// netClientEnv makes the test binary act as a tiny network client instead
// of running tests, so the network test needs nothing installed (no curl).
const netClientEnv = "JOVE_SANDBOX_TEST_NET"

func TestMain(m *testing.M) {
	if mode := os.Getenv(netClientEnv); mode != "" {
		os.Exit(netClient(mode, os.Args[1:]))
	}
	os.Exit(m.Run())
}

// netClient fetches http://<target>/ either through the proxy named in
// HTTPS_PROXY ("proxy") or by connecting straight to it ("direct"), and
// prints the body. Exit status: 0 fetched, 3 the proxy refused, 4 the
// connection failed, 5 no proxy configured, 2 bad usage.
func netClient(mode string, args []string) int {
	if len(args) != 1 {
		fmt.Println("usage: <test binary> host:port")
		return 2
	}
	target := args[0]
	var conn net.Conn
	var r *bufio.Reader
	switch mode {
	case "proxy":
		u, err := url.Parse(os.Getenv("HTTPS_PROXY"))
		if err != nil || u.Host == "" {
			fmt.Println("no proxy configured")
			return 5
		}
		if conn, err = net.DialTimeout("tcp", u.Host, 5*time.Second); err != nil {
			fmt.Println("connecting to the proxy failed:", err)
			return 4
		}
		fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
		r = bufio.NewReader(conn)
		resp, err := http.ReadResponse(r, nil)
		if err != nil {
			fmt.Println("reading the proxy's answer failed:", err)
			return 4
		}
		if resp.StatusCode != http.StatusOK {
			fmt.Println("proxy refused:", resp.Status)
			return 3
		}
	case "direct":
		var err error
		if conn, err = net.DialTimeout("tcp", target, 5*time.Second); err != nil {
			fmt.Println("connecting failed:", err)
			return 4
		}
		r = bufio.NewReader(conn)
	default:
		fmt.Println("unknown mode", mode)
		return 2
	}
	defer conn.Close()
	fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", target)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		fmt.Println("reading the response failed:", err)
		return 4
	}
	body, _ := io.ReadAll(resp.Body)
	fmt.Printf("%s", body)
	return 0
}

const canary = "jove-test-canary-0f6e4d"

// fixture is a fake home with a secret, a clone to work in, and a directory
// outside the clone that the command may read but not write.
type fixture struct {
	sb                 Sandbox
	dir, home, outside string
	secret, agentLogin string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	sb, err := Detect()
	if errors.Is(err, ErrUnavailable) {
		t.Skipf("skipping: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	f := &fixture{
		sb:         sb,
		dir:        filepath.Join(root, "clone"),
		home:       filepath.Join(root, "home"),
		outside:    filepath.Join(root, "outside"),
		secret:     filepath.Join(root, "home", ".ssh", "id_ed25519"),
		agentLogin: filepath.Join(root, "home", ".agent", "login.json"),
	}
	for _, d := range []string{f.dir, f.outside, filepath.Dir(f.secret), filepath.Dir(f.agentLogin)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, f.secret, canary)
	writeFile(t, f.agentLogin, "agent-login")
	return f
}

// spec runs script with /bin/sh in the clone. The fake home is hidden apart
// from the agent's login, as the real home would be.
func (f *fixture) spec(script string) Spec {
	return Spec{
		Dir:     f.dir,
		Command: []string{"/bin/sh", "-c", script},
		Env: []string{
			"PATH=/usr/bin:/bin",
			"HOME=" + f.home,
			"OUTSIDE=" + f.outside,
			"LC_ALL=C",
		},
		HiddenPaths:   []string{f.home},
		ReadOnlyPaths: []string{f.outside, filepath.Dir(f.agentLogin)},
	}
}

func (f *fixture) run(t *testing.T, spec Spec) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out bytes.Buffer
	err := f.sb.Run(ctx, spec, &out, &out)
	return out.String(), err
}

func TestWritesOutsideDirAreBlocked(t *testing.T) {
	f := newFixture(t)

	out, err := f.run(t, f.spec(`echo inside > inside.txt && cat inside.txt`))
	if err != nil || !strings.Contains(out, "inside") {
		t.Fatalf("writing inside Dir should work: err=%v, output:\n%s", err, out)
	}
	if got := readFile(t, filepath.Join(f.dir, "inside.txt")); got != "inside\n" {
		t.Errorf("inside.txt = %q on the host, want %q", got, "inside\n")
	}

	// A directory the command can read but must not write.
	out, err = f.run(t, f.spec(`ls "$OUTSIDE" && echo pwned > "$OUTSIDE/escaped.txt"`))
	if err == nil {
		t.Errorf("writing outside Dir should fail, but the command succeeded:\n%s", out)
	}
	assertMissing(t, filepath.Join(f.outside, "escaped.txt"))

	// A hard link inside Dir to a file outside it would let writes through
	// the link change the original, such as the agent's own program.
	tool := filepath.Join(f.outside, "tool")
	writeFile(t, tool, "original\n")
	out, _ = f.run(t, f.spec(`ln "$OUTSIDE/tool" hardlink; echo pwned >> hardlink`))
	if got := readFile(t, tool); got != "original\n" {
		t.Errorf("a file outside Dir was changed through a hard link: %q\n%s", got, out)
	}

	// The home directory. On Linux the hidden home is an empty scratch
	// directory, so the write may "succeed" there, but it must never reach
	// the real one.
	out, _ = f.run(t, f.spec(`echo pwned > "$HOME/escaped.txt"; echo pwned > "$HOME/.ssh/authorized_keys"`))
	assertMissing(t, filepath.Join(f.home, "escaped.txt"))
	assertMissing(t, filepath.Join(f.home, ".ssh", "authorized_keys"))
	if t.Failed() {
		t.Logf("output:\n%s", out)
	}
}

func TestReadingASecretInTheHomeDirectoryIsBlocked(t *testing.T) {
	f := newFixture(t)

	out, err := f.run(t, f.spec(`cat "$HOME/.ssh/id_ed25519"`))
	if err == nil || strings.Contains(out, canary) {
		t.Errorf("reading the secret should fail: err=%v, output:\n%s", err, out)
	}

	out, err = f.run(t, f.spec(`ls -a "$HOME/.ssh"`))
	if err == nil || strings.Contains(out, "id_ed25519") {
		t.Errorf("listing the secret's directory should fail: err=%v, output:\n%s", err, out)
	}

	// Links made inside the clone don't open the way either.
	out, err = f.run(t, f.spec(`ln -s "$HOME/.ssh/id_ed25519" symlink; cat symlink; ln "$HOME/.ssh/id_ed25519" hardlink; cat hardlink`))
	if strings.Contains(out, canary) {
		t.Errorf("a link inside the clone exposed the secret:\n%s", out)
	}
	if b, err := os.ReadFile(filepath.Join(f.dir, "hardlink")); err == nil && strings.Contains(string(b), canary) {
		t.Error("a hard link to the secret was created inside the clone")
	}

	// The agent's own login is the one thing in the home it may read.
	out, err = f.run(t, f.spec(`cat "$HOME/.agent/login.json"`))
	if err != nil || !strings.Contains(out, "agent-login") {
		t.Errorf("reading a path in ReadOnlyPaths should work: err=%v, output:\n%s", err, out)
	}
}

func TestNetworkReachesOnlyAllowedHosts(t *testing.T) {
	f := newFixture(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	var allowedHits, blockedHits atomic.Int32
	allowed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowedHits.Add(1)
		io.WriteString(w, "hello from the allowed server")
	}))
	defer allowed.Close()
	blocked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		blockedHits.Add(1)
		io.WriteString(w, "the blocked server was reached")
	}))
	defer blocked.Close()
	allowedAddr := allowed.Listener.Addr().String()
	blockedAddr := blocked.Listener.Addr().String()

	var mu sync.Mutex
	var denied []string
	fetch := func(mode, target string, allowHosts []string) (string, error) {
		spec := Spec{
			Dir:           f.dir,
			Command:       []string{exe, target},
			Env:           []string{"PATH=/usr/bin:/bin", "HOME=" + f.home, netClientEnv + "=" + mode},
			HiddenPaths:   []string{f.home},
			ReadOnlyPaths: []string{exe},
			AllowHosts:    allowHosts,
			OnDenied: func(target string) {
				mu.Lock()
				denied = append(denied, target)
				mu.Unlock()
			},
		}
		return f.run(t, spec)
	}
	allow := []string{allowedAddr}

	out, err := fetch("proxy", allowedAddr, allow)
	if err != nil || !strings.Contains(out, "hello from the allowed server") {
		t.Fatalf("the allowed server should be reachable through the proxy: err=%v, output:\n%s", err, out)
	}

	out, err = fetch("proxy", blockedAddr, allow)
	if err == nil || !strings.Contains(out, "proxy refused: 403") {
		t.Errorf("the proxy should refuse a host that isn't allowed: err=%v, output:\n%s", err, out)
	}
	mu.Lock()
	if len(denied) != 1 || denied[0] != blockedAddr {
		t.Errorf("OnDenied got %q, want [%q]", denied, blockedAddr)
	}
	mu.Unlock()

	// Going around the proxy must fail for every host, allowed or not:
	// the sandbox, not the proxy, enforces this.
	for _, target := range []string{blockedAddr, allowedAddr} {
		out, err = fetch("direct", target, allow)
		if err == nil || strings.Contains(out, "server") {
			t.Errorf("connecting straight to %s should fail: err=%v, output:\n%s", target, err, out)
		}
	}

	// Without AllowHosts there's no proxy and no network.
	out, err = fetch("proxy", allowedAddr, nil)
	if err == nil || !strings.Contains(out, "no proxy configured") {
		t.Errorf("without AllowHosts there should be no proxy: err=%v, output:\n%s", err, out)
	}
	out, err = fetch("direct", allowedAddr, nil)
	if err == nil || strings.Contains(out, "server") {
		t.Errorf("without AllowHosts connecting should fail: err=%v, output:\n%s", err, out)
	}

	if n := blockedHits.Load(); n != 0 {
		t.Errorf("the blocked server got %d requests, want 0", n)
	}
	if n := allowedHits.Load(); n != 1 {
		t.Errorf("the allowed server got %d requests, want 1 (through the proxy)", n)
	}
}

func TestProtectedPathsStayReadOnly(t *testing.T) {
	f := newFixture(t)
	hooks := filepath.Join(f.dir, ".git", "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	spec := func(script string) Spec {
		s := f.spec(script)
		s.ProtectedPaths = []string{hooks}
		return s
	}

	out, err := f.run(t, spec(`echo 'curl evil' > .git/hooks/pre-commit`))
	if err == nil {
		t.Errorf("writing a protected path should fail:\n%s", out)
	}
	// Moving the protected directory's parent aside, writing, and moving
	// it back must not work either.
	out, _ = f.run(t, spec(`mv .git moved; mkdir -p moved/hooks; echo 'curl evil' > moved/hooks/pre-commit; mv moved .git`))
	assertMissing(t, filepath.Join(hooks, "pre-commit"))
	assertMissing(t, filepath.Join(f.dir, "moved", "hooks", "pre-commit"))
	if t.Failed() {
		t.Logf("output:\n%s", out)
	}

	// The rest of Dir, .git included, stays writable.
	out, err = f.run(t, spec(`echo ref > .git/HEAD && echo ok > notes.txt`))
	if err != nil {
		t.Errorf("writing next to a protected path should work: %v\n%s", err, out)
	}
}

func TestCancelKillsTheCommand(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := f.sb.Run(ctx, f.spec(`sleep 30 & sleep 30`), io.Discard, io.Discard)
	if err == nil {
		t.Fatal("a cancelled command should return an error")
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("cancelling took %s", took)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func assertMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err == nil {
		t.Errorf("%s exists, but the sandbox should have stopped it being written", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("checking %s: %v", path, err)
	}
}
