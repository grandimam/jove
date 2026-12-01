package sandbox

import (
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// On Linux the sandboxed command has its own network namespace with nothing
// but loopback, so it can't reach the proxy on the host's loopback. Instead
// bubblewrap starts this same program inside the sandbox as a helper: it
// listens on the sandbox's loopback, relays each connection to the proxy's
// Unix socket (mounted into the sandbox), and runs the real command.
//
// The helper takes over in init, before main, whenever helperEnv is set, so
// any program that imports this package can serve as its own helper.

const (
	helperEnv         = "JOVE_SANDBOX_HELPER"
	helperListenEnv   = "JOVE_SANDBOX_LISTEN"
	helperUpstreamEnv = "JOVE_SANDBOX_UPSTREAM"
)

func init() {
	if os.Getenv(helperEnv) == "1" {
		os.Exit(runHelper(os.Args[1:]))
	}
}

// runHelper relays connections and runs command, returning the exit status
// to report for it.
func runHelper(command []string) int {
	listen, upstream := os.Getenv(helperListenEnv), os.Getenv(helperUpstreamEnv)
	for _, k := range []string{helperEnv, helperListenEnv, helperUpstreamEnv} {
		os.Unsetenv(k)
	}
	if len(command) == 0 {
		fmt.Fprintln(os.Stderr, "jove sandbox: the network helper was given no command")
		return 127
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		fmt.Fprintf(os.Stderr, "jove sandbox: can't start the network relay: %v\n", err)
		return 127
	}
	go relay(ln, upstream)

	cmd := exec.Command(command[0], command[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "jove sandbox: %v\n", err)
		return 127
	}
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		for s := range sigs {
			cmd.Process.Signal(s)
		}
	}()
	cmd.Wait()
	ws, _ := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return cmd.ProcessState.ExitCode()
}

func relay(ln net.Listener, upstream string) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			u, err := net.Dial("unix", upstream)
			if err != nil {
				return
			}
			defer u.Close()
			done := make(chan struct{}, 2)
			go func() { io.Copy(u, c); closeWrite(u); done <- struct{}{} }()
			go func() { io.Copy(c, u); closeWrite(c); done <- struct{}{} }()
			<-done
			<-done
		}()
	}
}
