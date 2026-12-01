package sandbox

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// sandboxExec is used by absolute path so a sandbox-exec earlier in PATH
// can't stand in for it.
const sandboxExec = "/usr/bin/sandbox-exec"

// platformHiddenPaths are hidden on macOS in addition to the home
// directory. /private/var/folders holds every user's temporary and cache
// directories; the sandbox gives each run its own temporary directory.
var platformHiddenPaths = []string{"/Users", "/Volumes", "/private/var/folders", "/private/tmp"}

type seatbelt struct{}

func detect() (Sandbox, error) {
	if _, err := os.Stat(sandboxExec); err != nil {
		return nil, fmt.Errorf("%w: %s is missing", ErrUnavailable, sandboxExec)
	}
	// sandbox-exec is deprecated, so check that it still works here. It
	// also fails inside another sandbox, which can't be nested.
	out, err := exec.Command(sandboxExec, "-p", "(version 1)(deny default)(allow process-exec)(allow file-read*)", "/usr/bin/true").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%w: sandbox-exec doesn't work here (%s); is jove already running inside a sandbox?",
			ErrUnavailable, strings.TrimSpace(string(out)+" "+err.Error()))
	}
	return seatbelt{}, nil
}

func (seatbelt) Name() string { return "seatbelt" }

func (seatbelt) Run(ctx context.Context, spec Spec, stdout, stderr io.Writer) error {
	p, err := newPlan(spec)
	if err != nil {
		return err
	}

	tmp, err := os.MkdirTemp("", "jove-sandbox-")
	if err != nil {
		return fmt.Errorf("can't create the sandbox's temporary directory: %w", err)
	}
	defer os.RemoveAll(tmp)
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		return err
	}
	p.write = append(p.write, tmp)
	env := append(p.env, "TMPDIR="+tmp+"/")

	var opt seatbeltOptions
	if len(p.allowHosts) > 0 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return fmt.Errorf("can't start the sandbox's network proxy: %w", err)
		}
		proxy, err := StartProxy(ln, p.allowHosts, p.onDenied)
		if err != nil {
			ln.Close()
			return err
		}
		defer proxy.Close()
		opt.proxyPort = ln.Addr().(*net.TCPAddr).Port
		env = append(env, proxyEnv(fmt.Sprintf("http://127.0.0.1:%d", opt.proxyPort))...)
	}
	if p.allowKeychain {
		if home, err := os.UserHomeDir(); err == nil {
			opt.keychains, _ = realPath(filepath.Join(home, "Library", "Keychains"))
		}
	}

	profile, params := seatbeltProfile(p, opt)
	args := []string{"-p", profile}
	for _, kv := range params {
		args = append(args, "-D", kv)
	}
	args = append(args, p.command...)

	cmd := exec.CommandContext(ctx, sandboxExec, args...)
	cmd.Dir = p.dir
	cmd.Env = env
	cmd.Stdin = p.stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	// A new session has no controlling terminal, so the command can't open
	// /dev/tty and type into the terminal jove runs in. It also makes the
	// command a process group leader, so cancelling kills its children too.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	return cmd.Run()
}
