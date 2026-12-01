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

// platformHiddenPaths are hidden on Linux in addition to the home
// directory. /run holds sockets for ssh-agent, D-Bus and Docker; /tmp and
// /var/tmp are replaced with empty ones.
var platformHiddenPaths = []string{"/home", "/root", "/mnt", "/media", "/run", "/tmp", "/var/tmp"}

type bubblewrap struct{ path string }

func detect() (Sandbox, error) {
	path, err := exec.LookPath("bwrap")
	if err != nil {
		return nil, fmt.Errorf("%w: bubblewrap isn't installed (install the bubblewrap package)", ErrUnavailable)
	}
	out, err := exec.Command(path,
		"--die-with-parent", "--unshare-all",
		"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc",
		"--", "true").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%w: bubblewrap can't create a sandbox here (%s); unprivileged user namespaces may be turned off",
			ErrUnavailable, strings.TrimSpace(string(out)+" "+err.Error()))
	}
	return bubblewrap{path}, nil
}

func (bubblewrap) Name() string { return "bubblewrap" }

func (b bubblewrap) Run(ctx context.Context, spec Spec, stdout, stderr io.Writer) error {
	p, err := newPlan(spec)
	if err != nil {
		return err
	}
	// /tmp is one of the hidden paths, so inside it's empty and private.
	env := append(p.env, "TMPDIR=/tmp")

	var n *bwrapNet
	if len(p.allowHosts) > 0 {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("can't find this program to run as the sandbox's network helper: %w", err)
		}
		sockDir, err := os.MkdirTemp("", "jove-sandbox-net-")
		if err != nil {
			return fmt.Errorf("can't create the sandbox's proxy directory: %w", err)
		}
		defer os.RemoveAll(sockDir)
		ln, err := net.Listen("unix", filepath.Join(sockDir, proxySocketName))
		if err != nil {
			return fmt.Errorf("can't start the sandbox's network proxy: %w", err)
		}
		proxy, err := StartProxy(ln, p.allowHosts, p.onDenied)
		if err != nil {
			ln.Close()
			return err
		}
		defer proxy.Close()
		n = &bwrapNet{helper: exe, sockDir: sockDir}
		env = append(env, proxyEnv("http://"+innerProxyAddr)...)
		env = append(env,
			helperEnv+"=1",
			helperListenEnv+"="+innerProxyAddr,
			helperUpstreamEnv+"="+netDir+"/"+proxySocketName,
		)
	}

	cmd := exec.CommandContext(ctx, b.path, bwrapArgs(p, n)...)
	cmd.Dir = p.dir
	cmd.Env = env
	cmd.Stdin = p.stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	// bubblewrap's --die-with-parent and PID namespace take the command's
	// children down with it; the new session keeps it off jove's terminal.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	return cmd.Run()
}
