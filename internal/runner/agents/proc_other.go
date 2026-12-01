//go:build !unix

package agents

import "os/exec"

// Process groups are a Unix idea; elsewhere, stopping the agent stops only
// the agent itself.
func setProcessGroup(cmd *exec.Cmd) {}

func killProcessGroup(cmd *exec.Cmd) {}
