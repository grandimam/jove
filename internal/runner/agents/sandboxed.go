package agents

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"jove.run/jove/internal/sandbox"
)

// Box runs an agent inside the task's sandbox (docs/sandbox.md). The runner
// sets Job.Box for every task when this machine has a sandbox. Inside it the
// agent may run commands, since the sandbox, not the agent's own permission
// rules, is the boundary: it sees only the clone and an empty scratch home,
// can't write the clone's .git, and reaches only its own servers.
type Box struct {
	Sandbox sandbox.Sandbox
	// Home is the task's scratch home directory: empty, writable, and
	// outside the clone, so nothing the agent leaves there reaches the
	// pull request. It's deleted with the task.
	Home string
	// Hidden are directories hidden as well as the sandbox's defaults, such
	// as the runner's work root with other tasks' files.
	Hidden []string
	// OnDenied is called with each "host:port" the sandbox refused.
	OnDenied func(target string)
	// Secret is called with each login string the agent can read inside the
	// sandbox, so the runner can keep them out of what it sends and prints.
	Secret func(s string)

	// Getenv reads the runner's environment, which never reaches the agent
	// as a whole: only to find the agent's login, or to pass on the one
	// variable that is the login. Nil means os.Getenv.
	Getenv func(key string) string
	// UserHome is the member's own home directory, where agents keep their
	// logins. Empty means os.UserHomeDir().
	UserHome string
	// User is the member's login name, for USER and LOGNAME. Empty means the
	// current user's.
	User string

	goos string // runtime.GOOS unless a test says otherwise
}

func (b *Box) getenv(key string) string {
	if b.Getenv != nil {
		return b.Getenv(key)
	}
	return os.Getenv(key)
}

func (b *Box) userHome() string {
	if b.UserHome != "" {
		return b.UserHome
	}
	home, _ := os.UserHomeDir()
	return home
}

func (b *Box) user() string {
	if b.User != "" {
		return b.User
	}
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return b.getenv("USER")
}

func (b *Box) os() string {
	if b.goos != "" {
		return b.goos
	}
	return runtime.GOOS
}

func (b *Box) secret(s string) {
	if b.Secret != nil && s != "" {
		b.Secret(s)
	}
}

// Sandboxed is an agent whose Run honours Job.Box. Every real agent is.
type Sandboxed interface {
	Agent
	sandboxed()
}

func (*Claude) sandboxed()   {}
func (*Codex) sandboxed()    {}
func (*Opencode) sandboxed() {}

// setup is an agent's own part of a sandboxed run.
type setup struct {
	args  []string // the command line after the program
	env   []string // added to the base environment
	hosts []string // where the agent may connect
	// roots are directories the agent's installer puts it in; one that holds
	// the agent's program is readable, for the files it ships with.
	roots    []string
	keychain bool // use the macOS login keychain (and link it into Home)
	logins   []*loginCopy
	notes    []string        // said before the run
	after    func(io.Writer) // called after the run, after logins are put back
}

// runBoxed runs the agent's program, at path, inside the sandbox.
func (c command) runBoxed(ctx context.Context, path string, log io.Writer, onLine func([]byte)) (string, error) {
	st, err := c.prepare()
	if err != nil {
		return "", err
	}
	defer func() {
		for _, l := range st.logins {
			l.putBack(log)
			os.Remove(l.inside) // not left behind in a task directory kept for debugging
		}
		if st.after != nil {
			st.after(log)
		}
	}()
	for _, n := range st.notes {
		say(log, "%s", n)
	}
	spec, err := sandboxSpec(c.dir, c.box, path, st, c.stdin)
	if err != nil {
		return "", err
	}
	stdout := &lineWriter{line: onLine}
	stderr := &tailWriter{log: log}
	err = c.box.Sandbox.Run(ctx, spec, stdout, stderr)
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

// sandboxSpec builds the sandbox's Spec for running the agent's program,
// found at path, in dir. Its environment is built from scratch: the runner's
// own, which may hold jove's token, never reaches the agent.
func sandboxSpec(dir string, box *Box, path string, st *setup, stdin string) (sandbox.Spec, error) {
	readOnly := linkPaths(path)
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return sandbox.Spec{}, err
	}
	if !slices.Contains(readOnly, target) {
		readOnly = append(readOnly, target)
	}
	for _, root := range st.roots {
		if r, err := filepath.EvalSymlinks(root); err == nil && within(target, r) {
			readOnly = append(readOnly, root)
		}
	}
	return sandbox.Spec{
		Dir:            dir,
		Command:        append([]string{path}, st.args...),
		Env:            append(baseEnv(box, filepath.Dir(path)), st.env...),
		Stdin:          strings.NewReader(stdin),
		ReadOnlyPaths:  readOnly,
		WritablePaths:  []string{box.Home},
		ProtectedPaths: []string{filepath.Join(dir, ".git")},
		HiddenPaths:    box.Hidden,
		AllowHosts:     st.hosts,
		AllowKeychain:  st.keychain,
		OnDenied:       box.OnDenied,
	}, nil
}

// linkPaths is path as written and, if its directory goes through a
// symbolic link, as the kernel sees it: running a program through a link
// reads the link itself, at its real location, before its target.
func linkPaths(path string) []string {
	paths := []string{path}
	if d, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		if real := filepath.Join(d, filepath.Base(path)); real != path {
			paths = append(paths, real)
		}
	}
	return paths
}

// baseEnv is what every agent gets in the sandbox. The scratch HOME matters:
// with the real home hidden, tools get "operation not permitted" on
// dotfiles, which git treats as fatal; in an empty home they're simply
// missing.
func baseEnv(box *Box, agentDir string) []string {
	user := box.user()
	lang := box.getenv("LANG")
	if lang == "" {
		lang = "C.UTF-8"
		if box.os() == "darwin" {
			lang = "en_US.UTF-8"
		}
	}
	hidden := append(sandbox.DefaultHiddenPaths(), box.Hidden...)
	return []string{
		"HOME=" + box.Home,
		"USER=" + user,
		"LOGNAME=" + user,
		"LANG=" + lang,
		"TERM=dumb",
		"GIT_TERMINAL_PROMPT=0",
		"PATH=" + sandboxPath(agentDir, box.getenv("PATH"), box.os(), hidden),
		"SHELL=" + sandboxShell(box.getenv("SHELL"), hidden),
	}
}

// sandboxPath is the agent's directory, then the member's own PATH without
// what the sandbox hides (version-manager shims under the home directory
// don't work with a scratch home anyway), then the system directories.
func sandboxPath(agentDir, memberPath, goos string, hidden []string) string {
	dirs := []string{agentDir}
	add := func(d string) {
		if !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	for _, d := range filepath.SplitList(memberPath) {
		if filepath.IsAbs(d) && !isHidden(filepath.Clean(d), hidden) {
			add(filepath.Clean(d))
		}
	}
	system := []string{"/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"}
	if goos == "darwin" {
		system = append([]string{"/opt/homebrew/bin"}, system...)
	}
	for _, d := range system {
		add(d)
	}
	return strings.Join(dirs, string(filepath.ListSeparator))
}

// sandboxShell is the member's shell if the sandbox can run it, else a
// system one. Claude Code wants bash or zsh.
func sandboxShell(memberShell string, hidden []string) string {
	if filepath.IsAbs(memberShell) && !isHidden(filepath.Clean(memberShell), hidden) {
		if _, err := os.Stat(memberShell); err == nil {
			return memberShell
		}
	}
	for _, sh := range []string{"/bin/bash", "/bin/zsh"} {
		if _, err := os.Stat(sh); err == nil {
			return sh
		}
	}
	return "/bin/sh"
}

// isHidden reports whether path is inside one of the hidden directories, as
// written or with symbolic links resolved.
func isHidden(path string, hidden []string) bool {
	paths := []string{path}
	if r, err := filepath.EvalSymlinks(path); err == nil {
		paths = append(paths, r)
	}
	for _, h := range hidden {
		hs := []string{filepath.Clean(h)}
		if r, err := filepath.EvalSymlinks(h); err == nil {
			hs = append(hs, r)
		}
		for _, p := range paths {
			for _, h := range hs {
				if within(p, h) {
					return true
				}
			}
		}
	}
	return false
}

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	return path == dir || dir == "/" || strings.HasPrefix(path, dir+string(filepath.Separator))
}

// linkKeychains makes the macOS login keychain findable from the scratch
// home: the Security framework looks for it through $HOME.
func linkKeychains(box *Box) error {
	link := filepath.Join(box.Home, "Library", "Keychains")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		return err
	}
	return os.Symlink(filepath.Join(box.userHome(), "Library", "Keychains"), link)
}
