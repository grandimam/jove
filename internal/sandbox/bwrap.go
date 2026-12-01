package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// This file builds bubblewrap's arguments. It has no build tag so they can
// be checked on any system; bwrap_linux.go runs them.

// Inside the sandbox, the network helper and the proxy's socket live under
// sandboxRunDir, which sits on the empty /run that hides the host's.
const (
	sandboxRunDir   = "/run/jove-sandbox"
	helperPath      = sandboxRunDir + "/helper"
	netDir          = sandboxRunDir + "/net"
	proxySocketName = "proxy.sock"
	// innerProxyAddr is where the helper listens inside the sandbox's own
	// network namespace; it relays each connection to the proxy's socket.
	innerProxyAddr = "127.0.0.1:3128"
)

// bwrapNet is set when the command gets network access through the helper.
type bwrapNet struct {
	helper  string // this program on the host, run inside as the helper
	sockDir string // host directory that holds the proxy's socket
}

// bwrapArgs returns bubblewrap's arguments for p, ending with the command.
//
// The command sees the whole filesystem read-only, with an empty directory
// mounted over each hidden one. Paths that are readable, writable or
// protected are then mounted back on top, shallowest first, so a deeper rule
// wins over a shallower one: Dir is writable but Dir/.git can be read-only.
// It gets new user, PID, IPC, UTS and network namespaces, so it sees no other
// processes and has no network except its own loopback.
func bwrapArgs(p *plan, n *bwrapNet) []string {
	a := []string{
		"--die-with-parent",
		"--new-session", // no controlling terminal to type into
		"--unshare-all",
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
	}

	type mount struct {
		flag, path string
		order      int // breaks ties at the same path: later wins
	}
	var mounts []mount
	for _, h := range p.hidden {
		// A hidden directory inside a reopened one stays open, as on macOS.
		if slices.ContainsFunc(p.read, func(r string) bool { return within(h, r) }) ||
			slices.ContainsFunc(p.write, func(w string) bool { return within(h, w) }) {
			continue
		}
		if fi, err := os.Lstat(h); err == nil && fi.IsDir() {
			mounts = append(mounts, mount{"--tmpfs", h, 0})
		}
	}
	for _, r := range p.read {
		mounts = append(mounts, mount{"--ro-bind-try", r, 1})
	}
	for _, w := range p.write {
		mounts = append(mounts, mount{"--bind-try", w, 2})
	}
	for _, pr := range p.protected {
		mounts = append(mounts, mount{"--ro-bind-try", pr, 3})
	}
	slices.SortStableFunc(mounts, func(x, y mount) int {
		if d := depth(x.path) - depth(y.path); d != 0 {
			return d
		}
		return x.order - y.order
	})
	for _, m := range mounts {
		if m.flag == "--tmpfs" {
			a = append(a, m.flag, m.path)
		} else {
			a = append(a, m.flag, m.path, m.path)
		}
	}

	if n != nil {
		a = append(a,
			"--bind", n.sockDir, netDir,
			"--ro-bind", n.helper, helperPath,
		)
	}
	a = append(a, "--chdir", p.dir, "--")
	if n != nil {
		a = append(a, helperPath)
	}
	return append(a, p.command...)
}

func depth(path string) int {
	return strings.Count(filepath.Clean(path), string(filepath.Separator))
}
