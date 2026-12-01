//go:build unix

package agents

import (
	"os/exec"
	"syscall"
)

// setProcessGroup runs the agent in a process group of its own, so stopping
// it also stops the tools and servers it started.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		// Ask nicely first; Wait kills the agent itself after waitDelay.
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	}
}

// killProcessGroup stops whatever the agent left running once it's gone:
// its clone is about to be deleted.
func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
