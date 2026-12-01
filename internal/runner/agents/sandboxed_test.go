package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"jove.run/jove/internal/sandbox"
)

// These tests build sandboxed runs against a fake home with fake installs
// and logins; nothing here reads the real home or runs a real agent.

// fakeHome is a member's home directory with an agent installed the way its
// installer does it: a link on PATH to the real program.
type fakeHome struct {
	t       *testing.T
	dir     string // the member's home
	scratch string // the task's scratch home
	clone   string
	env     map[string]string // the runner's environment
	secrets []string
	mu      sync.Mutex
}

func newFakeHome(t *testing.T) *fakeHome {
	t.Helper()
	root := t.TempDir()
	h := &fakeHome{t: t, dir: filepath.Join(root, "home"), scratch: filepath.Join(root, "task", "home"), clone: filepath.Join(root, "task", "clone")}
	for _, d := range []string{h.dir, h.scratch, filepath.Join(h.clone, ".git")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	h.env = map[string]string{
		"PATH":       "/usr/bin:/bin:" + filepath.Join(h.dir, "go", "bin") + ":relative/bin",
		"LANG":       "en_GB.UTF-8",
		"SHELL":      "/bin/sh",
		"JOVE_TOKEN": "jt_must-not-reach-the-agent",
		"AWS_SECRET": "must-not-reach-the-agent-either",
	}
	return h
}

func (h *fakeHome) box(goos string) *Box {
	return &Box{
		Home:     h.scratch,
		Hidden:   []string{h.dir},
		UserHome: h.dir,
		User:     "aisha",
		Getenv:   func(k string) string { return h.env[k] },
		Secret: func(s string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.secrets = append(h.secrets, s)
		},
		OnDenied: func(string) {},
		goos:     goos,
	}
}

func (h *fakeHome) write(rel, content string, mode os.FileMode) string {
	h.t.Helper()
	path := filepath.Join(h.dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		h.t.Fatal(err)
	}
	return path
}

// install puts a program at target (relative to the home) and a link to it
// at link, and returns the link and the program's resolved path.
func (h *fakeHome) install(link, target, script string) (string, string) {
	h.t.Helper()
	t := h.write(target, script, 0o755)
	l := filepath.Join(h.dir, link)
	if link != target {
		if err := os.MkdirAll(filepath.Dir(l), 0o700); err != nil {
			h.t.Fatal(err)
		}
		if err := os.Symlink(t, l); err != nil {
			h.t.Fatal(err)
		}
	}
	resolved, err := filepath.EvalSymlinks(t)
	if err != nil {
		h.t.Fatal(err)
	}
	return l, resolved
}

// programPaths are the agent's program paths the sandbox must let it read:
// the link on PATH, the link again with its directory resolved (here the
// temporary directory goes through /var -> /private/var on macOS, and the
// kernel sees that path), and the program it points to.
func programPaths(link, target string) []string {
	paths := []string{link}
	dir, _ := filepath.EvalSymlinks(filepath.Dir(link))
	for _, p := range []string{filepath.Join(dir, filepath.Base(link)), target} {
		if !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	return paths
}

func (h *fakeHome) hasSecret(s string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Contains(h.secrets, s)
}

// wantEnv is the environment every sandboxed agent starts from, with the
// agent's program in agentDir.
func (h *fakeHome) wantEnv(agentDir string, extra ...string) []string {
	return append([]string{
		"HOME=" + h.scratch,
		"USER=aisha",
		"LOGNAME=aisha",
		"LANG=en_GB.UTF-8",
		"TERM=dumb",
		"GIT_TERMINAL_PROMPT=0",
		// The member's PATH without what the sandbox hides or relative
		// entries, then the system directories.
		"PATH=" + agentDir + ":/usr/bin:/bin:/opt/homebrew/bin:/usr/local/bin:/usr/sbin:/sbin",
		"SHELL=/bin/sh",
	}, extra...)
}

func checkSpec(t *testing.T, h *fakeHome, spec sandbox.Spec, command, env, readOnly, hosts []string, keychain bool) {
	t.Helper()
	sameArgs(t, spec.Command, command)
	if strings.Join(spec.Env, "\n") != strings.Join(env, "\n") {
		t.Errorf("env:\n got %q\nwant %q", spec.Env, env)
	}
	for _, kv := range spec.Env {
		if strings.Contains(kv, "must-not-reach") {
			t.Errorf("the runner's environment reached the agent: %s", kv)
		}
	}
	if !slices.Equal(spec.ReadOnlyPaths, readOnly) {
		t.Errorf("read-only paths:\n got %q\nwant %q", spec.ReadOnlyPaths, readOnly)
	}
	if !slices.Equal(spec.AllowHosts, hosts) {
		t.Errorf("hosts = %q, want %q", spec.AllowHosts, hosts)
	}
	if spec.AllowKeychain != keychain {
		t.Errorf("keychain = %v, want %v", spec.AllowKeychain, keychain)
	}
	if spec.Dir != h.clone || !slices.Equal(spec.WritablePaths, []string{h.scratch}) ||
		!slices.Equal(spec.ProtectedPaths, []string{filepath.Join(h.clone, ".git")}) ||
		!slices.Equal(spec.HiddenPaths, []string{h.dir}) || spec.OnDenied == nil || spec.AllowLoopback {
		t.Errorf("spec = dir %s, writable %q, protected %q, hidden %q, loopback %v", spec.Dir, spec.WritablePaths, spec.ProtectedPaths, spec.HiddenPaths, spec.AllowLoopback)
	}
	if b, _ := io.ReadAll(spec.Stdin); string(b) != "the prompt" {
		t.Errorf("stdin = %q", b)
	}
}

func TestClaudeSandboxSpec(t *testing.T) {
	args := []string{"--print", "--output-format", "stream-json", "--verbose", "--strict-mcp-config",
		"--permission-mode", "bypassPermissions", "--no-session-persistence"}
	envFor := func(h *fakeHome) []string {
		return []string{"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1",
			"CLAUDE_CODE_TMPDIR=" + filepath.Join(h.scratch, "tmp")}
	}

	t.Run("token", func(t *testing.T) {
		h := newFakeHome(t)
		env := envFor(h)
		link, target := h.install(".local/bin/claude", ".local/share/claude/versions/9.9.9", "#!/bin/sh\n")
		h.env["CLAUDE_CODE_OAUTH_TOKEN"] = "sk-ant-oat01-test-token-0123456789"
		box := h.box("darwin")
		st, err := (&Claude{Trust: false}).sandboxSetup(box)
		if err != nil {
			t.Fatal(err)
		}
		spec, err := sandboxSpec(h.clone, box, link, st, "the prompt")
		if err != nil {
			t.Fatal(err)
		}
		checkSpec(t, h, spec, append([]string{link}, args...),
			h.wantEnv(filepath.Dir(link), append(env, "CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-test-token-0123456789")...),
			append(programPaths(link, target), filepath.Join(h.dir, ".local", "share", "claude")),
			[]string{"api.anthropic.com", "platform.claude.com"}, false)
		if !h.hasSecret("sk-ant-oat01-test-token-0123456789") {
			t.Error("the token wasn't reported as a secret")
		}
		if _, err := os.Lstat(filepath.Join(h.scratch, "Library")); err == nil {
			t.Error("token mode shouldn't link the Keychain")
		}
	})

	t.Run("keychain", func(t *testing.T) {
		h := newFakeHome(t)
		link, target := h.install("bin/claude", "bin/claude", "#!/bin/sh\n") // not a link, outside any known root
		box := h.box("darwin")
		st, err := (&Claude{}).sandboxSetup(box)
		if err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Stat(filepath.Join(h.scratch, "tmp")); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
			t.Errorf("claude's temporary directory: %v, %v", fi, err)
		}
		spec, err := sandboxSpec(h.clone, box, link, st, "the prompt")
		if err != nil {
			t.Fatal(err)
		}
		checkSpec(t, h, spec, append([]string{link}, args...), h.wantEnv(filepath.Dir(link), envFor(h)...),
			programPaths(link, target), []string{"api.anthropic.com", "platform.claude.com"}, true)
		got, err := os.Readlink(filepath.Join(h.scratch, "Library", "Keychains"))
		if err != nil || got != filepath.Join(h.dir, "Library", "Keychains") {
			t.Errorf("Keychains link = %q, %v", got, err)
		}
	})

	t.Run("linux file", func(t *testing.T) {
		h := newFakeHome(t)
		if _, err := (&Claude{}).sandboxSetup(h.box("linux")); err == nil || !strings.Contains(err.Error(), "claude setup-token") {
			t.Errorf("without a login: %v", err)
		}
		h = newFakeHome(t)
		creds := `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-aaaaaaaaaaaaaaaaaaaa","refreshToken":"sk-ant-ort01-bbbbbbbbbbbbbbbbbbbb","expiresAt":1,"scopes":["user:inference"],"subscriptionType":"max"}}`
		h.write(".claude/.credentials.json", creds, 0o600)
		st, err := (&Claude{}).sandboxSetup(h.box("linux"))
		if err != nil {
			t.Fatal(err)
		}
		inside := filepath.Join(h.scratch, ".claude", ".credentials.json")
		checkCopied(t, inside, creds)
		if len(st.logins) != 1 || st.keychain || !h.hasSecret("sk-ant-ort01-bbbbbbbbbbbbbbbbbbbb") {
			t.Errorf("logins %d, keychain %v, secrets %q", len(st.logins), st.keychain, h.secrets)
		}
	})
}

func checkCopied(t *testing.T, path, want string) {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 || !fi.Mode().IsRegular() {
		t.Errorf("%s has mode %s, want a regular file with -rw-------", path, fi.Mode())
	}
	if b, _ := os.ReadFile(path); string(b) != want {
		t.Errorf("%s = %q, want %q", path, b, want)
	}
}

const codexAuth = `{"OPENAI_API_KEY":null,"tokens":{"id_token":"eyJhbGciOiJSUzI1NiJ9.id-token-one","access_token":"eyJhbGciOiJSUzI1NiJ9.access-one","refresh_token":"rt_refresh-token-one-0123456789","account_id":"0b1c2d3e-0000-4000-8000-000000000001"},"last_refresh":"2026-11-30T10:00:00.000Z"}`

func TestCodexSandboxSpec(t *testing.T) {
	h := newFakeHome(t)
	link, target := h.install(".local/bin/codex", ".codex/packages/standalone/releases/1.0.0/bin/codex", "#!/bin/sh\n")
	h.write(".codex/auth.json", codexAuth, 0o600)
	h.write(".codex/config.toml", "model = \"o3\"\n", 0o600)
	box := h.box("darwin")
	job := Job{Dir: h.clone, Box: box}
	last := filepath.Join(h.scratch, "codex-last-message.txt")
	st, err := (&Codex{Trust: true}).sandboxSetup(job, last)
	if err != nil {
		t.Fatal(err)
	}
	spec, err := sandboxSpec(h.clone, box, link, st, "the prompt")
	if err != nil {
		t.Fatal(err)
	}
	codexHome := filepath.Join(h.scratch, ".codex")
	checkSpec(t, h, spec,
		[]string{link, "exec", "--dangerously-bypass-approvals-and-sandbox", "--ephemeral", "--json", "--color", "never",
			"--cd", h.clone, "--output-last-message", last, "-"},
		h.wantEnv(filepath.Dir(link), "CODEX_HOME="+codexHome),
		append(programPaths(link, target), filepath.Join(h.dir, ".codex", "packages")),
		[]string{"chatgpt.com", "auth.openai.com", "api.openai.com"}, false)
	checkCopied(t, filepath.Join(codexHome, "auth.json"), codexAuth)
	if _, err := os.Stat(filepath.Join(codexHome, "config.toml")); err == nil {
		t.Error("your config.toml shouldn't reach the sandbox")
	}
	for _, s := range []string{"rt_refresh-token-one-0123456789", "eyJhbGciOiJSUzI1NiJ9.access-one"} {
		if !h.hasSecret(s) {
			t.Errorf("%q wasn't reported as a secret", s)
		}
	}
	if h.hasSecret("0b1c2d3e-0000-4000-8000-000000000001") || h.hasSecret("2026-11-30T10:00:00.000Z") {
		t.Error("account ids and timestamps aren't secrets")
	}

	// CODEX_HOME in the runner's environment moves the login.
	h = newFakeHome(t)
	elsewhere := filepath.Join(t.TempDir(), "codex-home")
	h.env["CODEX_HOME"] = elsewhere
	if err := os.MkdirAll(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(elsewhere, "auth.json"), []byte(codexAuth), 0o600); err != nil {
		t.Fatal(err)
	}
	box = h.box("linux")
	st, err = (&Codex{}).sandboxSetup(Job{Dir: h.clone, Box: box}, last)
	if err != nil || len(st.logins) != 1 || st.logins[0].real != filepath.Join(elsewhere, "auth.json") {
		t.Fatalf("with CODEX_HOME: %+v, %v", st, err)
	}

	// No file: the Keychain on macOS, an explanation elsewhere.
	h = newFakeHome(t)
	if st, err := (&Codex{}).sandboxSetup(Job{Dir: h.clone, Box: h.box("darwin")}, last); err != nil || !st.keychain {
		t.Errorf("macOS without auth.json: %+v, %v", st, err)
	}
	h = newFakeHome(t)
	if _, err := (&Codex{}).sandboxSetup(Job{Dir: h.clone, Box: h.box("linux")}, last); err == nil || !strings.Contains(err.Error(), "codex login") {
		t.Errorf("Linux without auth.json: %v", err)
	}
}

const opencodeAuth = `{"opencode-go":{"type":"api","key":"sk-opencode-go-key-0123456789abcdef"},"anthropic":{"type":"oauth","refresh":"sk-ant-ort01-refresh-0123456789","access":"sk-ant-oat01-access-0123456789","expires":1},"mystery":{"type":"api","key":"mystery-key-0123456789abcdef"}}`

func TestOpencodeSandboxSpec(t *testing.T) {
	h := newFakeHome(t)
	link, target := h.install(".opencode/bin/opencode", ".opencode/bin/opencode", "#!/bin/sh\n")
	h.write(".local/share/opencode/auth.json", opencodeAuth, 0o600)
	box := h.box("darwin")
	st, err := (&Opencode{}).sandboxSetup(Job{Dir: h.clone, Box: box})
	if err != nil {
		t.Fatal(err)
	}
	spec, err := sandboxSpec(h.clone, box, link, st, "the prompt")
	if err != nil {
		t.Fatal(err)
	}
	checkSpec(t, h, spec,
		[]string{link, "run", "--format", "json", "--agent", "build", "--dir", h.clone},
		h.wantEnv(filepath.Dir(link), opencodeConfig(opencodeTrusted)...),
		append(programPaths(link, target), filepath.Join(h.dir, ".opencode")),
		[]string{"models.dev", "api.anthropic.com", "console.anthropic.com", "opencode.ai", "*.opencode.ai"}, false)
	checkCopied(t, filepath.Join(h.scratch, ".local", "share", "opencode", "auth.json"), opencodeAuth)
	if !strings.Contains(strings.Join(st.notes, "\n"), "provider mystery") {
		t.Errorf("notes = %q", st.notes)
	}
	if !h.hasSecret("mystery-key-0123456789abcdef") {
		t.Error("an API key wasn't reported as a secret")
	}

	// XDG_DATA_HOME moves the login.
	h = newFakeHome(t)
	data := t.TempDir()
	h.env["XDG_DATA_HOME"] = data
	if err := os.MkdirAll(filepath.Join(data, "opencode"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "opencode", "auth.json"), []byte(opencodeAuth), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err = (&Opencode{}).sandboxSetup(Job{Dir: h.clone, Box: h.box("linux")})
	if err != nil || len(st.logins) != 1 {
		t.Fatalf("with XDG_DATA_HOME: %+v, %v", st, err)
	}
}

// copied sets up a Codex login copy as a run would, and returns it with the
// member's file and the copy in the scratch home.
func copiedCodexLogin(t *testing.T) (*fakeHome, *loginCopy, string, string) {
	t.Helper()
	h := newFakeHome(t)
	real := h.write(".codex/auth.json", codexAuth, 0o600)
	st, err := (&Codex{}).sandboxSetup(Job{Dir: h.clone, Box: h.box("linux")}, filepath.Join(h.scratch, "last"))
	if err != nil {
		t.Fatal(err)
	}
	return h, st.logins[0], real, filepath.Join(h.scratch, ".codex", "auth.json")
}

func rewrite(t *testing.T, path string, fn func(map[string]any)) string {
	t.Helper()
	var v map[string]any
	b, _ := os.ReadFile(path)
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	fn(v)
	out, _ := json.Marshal(v)
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func putBack(l *loginCopy) string {
	var log bytes.Buffer
	l.putBack(&log)
	return log.String()
}

func TestCodexLoginCopyBack(t *testing.T) {
	t.Run("unchanged", func(t *testing.T) {
		_, l, real, _ := copiedCodexLogin(t)
		if log := putBack(l); log != "" {
			t.Errorf("log = %q", log)
		}
		checkCopied(t, real, codexAuth)
	})

	t.Run("refreshed", func(t *testing.T) {
		h, l, real, inside := copiedCodexLogin(t)
		refreshed := rewrite(t, inside, func(v map[string]any) {
			tokens := v["tokens"].(map[string]any)
			tokens["access_token"] = "eyJhbGciOiJSUzI1NiJ9.access-two"
			tokens["refresh_token"] = "rt_refresh-token-two-0123456789"
			v["last_refresh"] = "2026-12-01T10:00:00.000Z"
		})
		log := putBack(l)
		if !strings.Contains(log, "saved codex's refreshed login back to "+real) {
			t.Errorf("log = %q", log)
		}
		checkCopied(t, real, refreshed)
		if strings.Contains(log, "rt_refresh") || strings.Contains(log, "eyJ") {
			t.Errorf("the log shows the login: %q", log)
		}
		if !h.hasSecret("rt_refresh-token-two-0123456789") {
			t.Error("the refreshed token wasn't reported as a secret")
		}
		leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(real), ".auth.json.jove-*"))
		if len(leftovers) != 0 {
			t.Errorf("temporary files left behind: %v", leftovers)
		}
	})

	t.Run("another account", func(t *testing.T) {
		_, l, real, inside := copiedCodexLogin(t)
		rewrite(t, inside, func(v map[string]any) {
			tokens := v["tokens"].(map[string]any)
			tokens["account_id"] = "0b1c2d3e-0000-4000-8000-0000000000ff"
			tokens["refresh_token"] = "rt_attackers-own-refresh-token"
		})
		log := putBack(l)
		if !strings.Contains(log, "didn't save codex's changed login") || !strings.Contains(log, "different account") {
			t.Errorf("log = %q", log)
		}
		checkCopied(t, real, codexAuth)
	})

	t.Run("an API key swapped in", func(t *testing.T) {
		_, l, real, inside := copiedCodexLogin(t)
		rewrite(t, inside, func(v map[string]any) { v["OPENAI_API_KEY"] = "sk-attacker-key-0123456789ABCDEF" })
		if log := putBack(l); !strings.Contains(log, "API key changed") {
			t.Errorf("log = %q", log)
		}
		checkCopied(t, real, codexAuth)
	})

	t.Run("not JSON", func(t *testing.T) {
		_, l, real, inside := copiedCodexLogin(t)
		os.WriteFile(inside, []byte("garbage"), 0o600)
		if log := putBack(l); !strings.Contains(log, "isn't valid JSON") {
			t.Errorf("log = %q", log)
		}
		checkCopied(t, real, codexAuth)
	})

	t.Run("changed outside meanwhile", func(t *testing.T) {
		_, l, real, inside := copiedCodexLogin(t)
		rewrite(t, inside, func(v map[string]any) { v["last_refresh"] = "2026-12-01T10:00:00.000Z" })
		os.WriteFile(real, []byte(codexAuth+" "), 0o600) // your own codex refreshed it
		if log := putBack(l); !strings.Contains(log, "changed outside the task meanwhile") {
			t.Errorf("log = %q", log)
		}
		checkCopied(t, real, codexAuth+" ")
	})

	t.Run("a link to another file", func(t *testing.T) {
		// The agent can't read the decoy, but the runner can: it must not
		// be tricked into reading it, let alone copying it over the login.
		h, l, real, inside := copiedCodexLogin(t)
		decoy := h.write(".ssh/auth.json", `{"OPENAI_API_KEY":null,"tokens":{"account_id":"0b1c2d3e-0000-4000-8000-000000000001","refresh_token":"decoy-secret-0123456789"}}`, 0o600)
		os.Remove(inside)
		if err := os.Symlink(decoy, inside); err != nil {
			t.Fatal(err)
		}
		if log := putBack(l); !strings.Contains(log, "link out of the task's home") {
			t.Errorf("log = %q", log)
		}
		checkCopied(t, real, codexAuth)
		if h.hasSecret("decoy-secret-0123456789") {
			t.Error("the runner read the file the link pointed to")
		}
		// Linking the directory instead doesn't help either.
		os.Remove(inside)
		dir := filepath.Dir(inside)
		os.RemoveAll(dir)
		if err := os.Symlink(filepath.Dir(decoy), dir); err != nil {
			t.Fatal(err)
		}
		if log := putBack(l); !strings.Contains(log, "link out of the task's home") {
			t.Errorf("directory link: log = %q", log)
		}
		checkCopied(t, real, codexAuth)
	})

	t.Run("removed", func(t *testing.T) {
		_, l, real, inside := copiedCodexLogin(t)
		os.Remove(inside)
		if log := putBack(l); log != "" {
			t.Errorf("log = %q", log)
		}
		checkCopied(t, real, codexAuth)
	})
}

func TestOpencodeLoginCopyBack(t *testing.T) {
	setup := func(t *testing.T) (*loginCopy, string, string) {
		h := newFakeHome(t)
		real := h.write(".local/share/opencode/auth.json", opencodeAuth, 0o600)
		st, err := (&Opencode{}).sandboxSetup(Job{Dir: h.clone, Box: h.box("linux")})
		if err != nil {
			t.Fatal(err)
		}
		return st.logins[0], real, filepath.Join(h.scratch, ".local", "share", "opencode", "auth.json")
	}

	l, real, inside := setup(t)
	refreshed := rewrite(t, inside, func(v map[string]any) {
		a := v["anthropic"].(map[string]any)
		a["access"], a["refresh"], a["expires"] = "sk-ant-oat01-access-two", "sk-ant-ort01-refresh-two", 2
	})
	if log := putBack(l); !strings.Contains(log, "saved opencode's refreshed login") {
		t.Errorf("log = %q", log)
	}
	checkCopied(t, real, refreshed)

	for name, change := range map[string]func(map[string]any){
		"a key":          func(v map[string]any) { v["opencode-go"].(map[string]any)["key"] = "sk-attacker" },
		"a new provider": func(v map[string]any) { v["openai"] = map[string]any{"type": "api", "key": "sk-attacker"} },
		"a provider gone": func(v map[string]any) {
			delete(v, "mystery")
		},
		"a type": func(v map[string]any) { v["anthropic"].(map[string]any)["type"] = "api" },
	} {
		l, real, inside := setup(t)
		rewrite(t, inside, change)
		if log := putBack(l); !strings.Contains(log, "changed more than its tokens") {
			t.Errorf("%s: log = %q", name, log)
		}
		checkCopied(t, real, opencodeAuth)
	}
}

// directSandbox runs a Spec without confining it, to test how an agent
// drives the sandbox without needing one.
type directSandbox struct{ specs []sandbox.Spec }

func (d *directSandbox) Name() string { return "direct" }

func (d *directSandbox) Run(ctx context.Context, spec sandbox.Spec, stdout, stderr io.Writer) error {
	d.specs = append(d.specs, spec)
	cmd := exec.CommandContext(ctx, spec.Command[0], spec.Command[1:]...)
	cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = spec.Dir, spec.Env, spec.Stdin, stdout, stderr
	return cmd.Run()
}

// A sandboxed Codex run end to end: the login goes in, the agent refreshes
// it, it comes back, and the summary comes from the final message.
func TestCodexRunsInTheBox(t *testing.T) {
	h := newFakeHome(t)
	h.write(".codex/auth.json", codexAuth, 0o600)
	link, _ := h.install(".local/bin/codex", ".codex/packages/standalone/bin/codex", `#!/bin/sh
cat > /dev/null
prev=""
for a in "$@"; do
  if [ "$prev" = "--output-last-message" ]; then printf 'Did it in the box.' > "$a"; fi
  prev="$a"
done
sed 's/access-one/access-two/' "$CODEX_HOME/auth.json" > "$CODEX_HOME/auth.json.tmp" && mv "$CODEX_HOME/auth.json.tmp" "$CODEX_HOME/auth.json"
echo '{"type":"item.completed","item":{"type":"agent_message","text":"working"}}'
echo '{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":2}}'
`)
	sb := &directSandbox{}
	box := h.box("linux")
	box.Sandbox = sb
	var log bytes.Buffer
	res, err := (&Codex{Bin: link}).Run(context.Background(), Job{Dir: h.clone, Prompt: "the prompt", Box: box}, &log)
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if res.Summary != "Did it in the box." {
		t.Errorf("summary = %q", res.Summary)
	}
	if len(sb.specs) != 1 || sb.specs[0].Command[1] != "exec" || sb.specs[0].Command[2] != "--dangerously-bypass-approvals-and-sandbox" {
		t.Fatalf("specs = %+v", sb.specs)
	}
	got, _ := os.ReadFile(filepath.Join(h.dir, ".codex", "auth.json"))
	if !strings.Contains(string(got), "access-two") {
		t.Errorf("the refreshed login wasn't saved: %s", got)
	}
	logHas(t, log.String(), "saved codex's refreshed login back")
	if _, err := os.Lstat(filepath.Join(h.scratch, ".codex", "auth.json")); err == nil {
		t.Error("the copy of the login was left in the scratch home")
	}
}
