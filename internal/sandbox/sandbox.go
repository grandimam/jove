// Package sandbox runs a command so that it can write only inside one
// directory, can't read the rest of the home directory, and can reach only
// listed hosts. The runner uses it to run a coding agent on a task that
// someone else wrote.
//
// Detect picks the mechanism the operating system offers: Seatbelt
// (sandbox-exec) on macOS and bubblewrap on Linux. Network access goes
// through an HTTP proxy, started for each run, that lets connections through
// only to listed hosts; the sandbox blocks every other connection.
//
// See docs/sandbox.md for the threat model and how the runner should call it
// for each agent.
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Sandbox runs commands under one operating system mechanism.
type Sandbox interface {
	// Name says which mechanism this is: "seatbelt" or "bubblewrap".
	Name() string

	// Run runs spec.Command in the sandbox and waits for it to exit. Its
	// output goes to stdout and stderr. When ctx is done, the command and
	// everything it started are killed.
	//
	// A command that ran and exited with a non-zero status returns an
	// *exec.ExitError.
	Run(ctx context.Context, spec Spec, stdout, stderr io.Writer) error
}

// Spec describes one sandboxed run. Paths must be absolute.
type Spec struct {
	// Dir is the task's working directory, usually a fresh clone. The
	// command starts here and may read and write anything beneath it.
	Dir string

	// Command is the program and its arguments. A program name without a
	// slash is looked up in the PATH given in Env.
	Command []string

	// Env is the command's whole environment; nothing is inherited from the
	// caller. The sandbox sets TMPDIR to a private temporary directory and,
	// when AllowHosts is not empty, points the usual proxy variables at its
	// proxy.
	Env []string

	// Stdin is the command's standard input. Nil means no input.
	Stdin io.Reader

	// ReadOnlyPaths are files and directories the command may read even
	// though they sit inside a hidden path, such as the agent's program and
	// its login under the home directory.
	ReadOnlyPaths []string

	// WritablePaths are files and directories outside Dir that the command
	// may read and write, such as the agent's session state. For a file,
	// siblings named after it with a dot suffix ("state.json.tmp") are
	// writable too on macOS, so that atomic saves work.
	WritablePaths []string

	// ProtectedPaths stay read-only even inside Dir or WritablePaths, such
	// as the clone's .git directory or an agent's settings file.
	ProtectedPaths []string

	// HiddenPaths are added to DefaultHiddenPaths: directories the command
	// can't read at all, apart from what ReadOnlyPaths and WritablePaths
	// open up again.
	HiddenPaths []string

	// AllowHosts lists where the command may connect, through the proxy:
	// "api.anthropic.com", "*.npmjs.org" (any subdomain),
	// "registry.example.com:8443" or "10.0.0.5:3000". A host without a port
	// allows ports 80 and 443; "host:*" allows any port. Empty means no
	// network at all.
	AllowHosts []string

	// AllowLoopback lets the command listen on and connect to any port on
	// the loopback interface, which test suites often need. On macOS that
	// also reaches every other program listening on this machine's
	// loopback, so it's off by default. On Linux the sandbox has its own
	// private loopback, which is always allowed, and this has no effect.
	AllowLoopback bool

	// AllowKeychain lets the command use the macOS login keychain, where
	// Claude Code keeps its login. It has no effect on Linux.
	AllowKeychain bool

	// OnDenied, if set, is called with each "host:port" the proxy refused.
	// It may be called from several goroutines at once.
	OnDenied func(target string)
}

// ErrUnavailable means this machine has no working sandbox. Detect wraps it
// with the reason.
var ErrUnavailable = errors.New("no sandbox is available on this machine")

// Detect returns the sandbox this machine supports, after checking that it
// actually works. When there is none, the error wraps ErrUnavailable and
// says why.
func Detect() (Sandbox, error) {
	return detect()
}

// DefaultHiddenPaths returns the directories every run hides: the home
// directory, other people's home directories, mounted volumes and shared
// temporary directories.
func DefaultHiddenPaths() []string {
	var paths []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		paths = append(paths, home)
	}
	return append(paths, platformHiddenPaths...)
}

// plan is a Spec checked and resolved into what a backend needs.
type plan struct {
	dir     string
	command []string
	env     []string // without TMPDIR or proxy variables; backends add them
	stdin   io.Reader

	hidden    []string // directories nobody may read
	read      []string // readable, possibly inside hidden ones
	write     []string // writable (and readable), Dir included
	protected []string // read-only even inside writable ones

	allowHosts    []string
	allowLoopback bool
	allowKeychain bool
	onDenied      func(string)
}

// newPlan checks spec and resolves every path through symbolic links, since
// both Seatbelt and bubblewrap act on real paths.
func newPlan(spec Spec) (*plan, error) {
	if len(spec.Command) == 0 || spec.Command[0] == "" {
		return nil, errors.New("the sandbox needs a command to run")
	}
	if spec.Dir == "" {
		return nil, errors.New("the sandbox needs a working directory (Dir)")
	}
	dir, err := realPath(spec.Dir)
	if err != nil {
		return nil, fmt.Errorf("working directory: %w", err)
	}
	if fi, err := os.Stat(dir); err != nil {
		return nil, fmt.Errorf("working directory: %w", err)
	} else if !fi.IsDir() {
		return nil, fmt.Errorf("working directory %s is not a directory", dir)
	}

	p := &plan{
		dir:           dir,
		command:       spec.Command,
		stdin:         spec.Stdin,
		allowHosts:    spec.AllowHosts,
		allowLoopback: spec.AllowLoopback,
		allowKeychain: spec.AllowKeychain,
		onDenied:      spec.OnDenied,
		env:           withoutVars(spec.Env, managedVars),
	}
	if _, err := parseHostRules(spec.AllowHosts); err != nil {
		return nil, err
	}
	// A hidden path that doesn't exist hides nothing, but resolving it the
	// same way keeps the comparisons below honest.
	if p.hidden, err = realPaths(append(DefaultHiddenPaths(), spec.HiddenPaths...), false); err != nil {
		return nil, fmt.Errorf("hidden paths: %w", err)
	}
	if p.read, err = realPaths(spec.ReadOnlyPaths, true); err != nil {
		return nil, fmt.Errorf("read-only paths: %w", err)
	}
	if p.write, err = realPaths(append([]string{dir}, spec.WritablePaths...), true); err != nil {
		return nil, fmt.Errorf("writable paths: %w", err)
	}
	if p.protected, err = realPaths(spec.ProtectedPaths, false); err != nil {
		return nil, fmt.Errorf("protected paths: %w", err)
	}

	// Making a hidden directory (or one of its parents) writable would undo
	// the hiding: Dir = $HOME is a mistake, not a policy.
	for _, w := range p.write {
		for _, h := range p.hidden {
			if within(h, w) {
				return nil, fmt.Errorf("%s can't be writable: it contains %s, which must stay hidden", w, h)
			}
		}
	}
	return p, nil
}

// managedVars are environment variables the sandbox sets itself, so any
// copies in Spec.Env are dropped.
var managedVars = []string{
	"TMPDIR",
	"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY",
	"http_proxy", "https_proxy", "all_proxy", "no_proxy",
	"NODE_USE_ENV_PROXY",
}

// proxyEnv points the proxy variables that common tools read (curl, git,
// npm, pip, Go, Rust's reqwest, Bun and Node) at proxyURL.
func proxyEnv(proxyURL string) []string {
	return []string{
		"HTTP_PROXY=" + proxyURL, "HTTPS_PROXY=" + proxyURL, "ALL_PROXY=" + proxyURL,
		"http_proxy=" + proxyURL, "https_proxy=" + proxyURL, "all_proxy=" + proxyURL,
		// Node's built-in fetch ignores the variables above unless asked.
		"NODE_USE_ENV_PROXY=1",
	}
}

func withoutVars(env, names []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(names, name) {
			out = append(out, kv)
		}
	}
	return out
}

// realPaths resolves each path with realPath and drops duplicates. With
// keepLink, a path that goes through a symbolic link is kept as written as
// well as resolved, because opening the link reads the link itself.
func realPaths(paths []string, keepLink bool) ([]string, error) {
	var out []string
	for _, p := range paths {
		if p == "" {
			continue
		}
		r, err := realPath(p)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
		if c := filepath.Clean(p); keepLink && c != r && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out, nil
}

// realPath makes p absolute and resolves symbolic links in as much of it as
// exists; the missing rest is appended unchanged.
func realPath(p string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("%q is not an absolute path", p)
	}
	p = filepath.Clean(p)
	rest := ""
	for cur := p; ; {
		r, err := filepath.EvalSymlinks(cur)
		if err == nil {
			return filepath.Join(r, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p, nil
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	if path == dir || dir == "/" {
		return true
	}
	return strings.HasPrefix(path, dir+string(filepath.Separator))
}
