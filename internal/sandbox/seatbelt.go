package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// This file builds Seatbelt profiles. It has no build tag so the profile can
// be checked on any system; seatbelt_darwin.go runs it.
//
// Seatbelt applies the last rule that matches an operation, so each section
// below narrows or reopens what the sections above it decided. The base
// lists draw on Chromium's and Codex's Seatbelt policies.

// seatbeltOptions are the parts of a profile that come from the run rather
// than the Spec.
type seatbeltOptions struct {
	proxyPort int    // 0 means no network
	keychains string // the login keychain directory, when the keychain is allowed
}

// seatbeltProfile returns the profile for p and the parameters to pass to
// sandbox-exec as -D name=value. Paths go in only as parameters, never
// pasted into the profile text, so no path can change what the profile
// means.
func seatbeltProfile(p *plan, opt seatbeltOptions) (profile string, params []string) {
	b := &sbpl{}
	b.line(seatbeltBase)

	if opt.proxyPort != 0 {
		b.line("; Certificate checks for TLS. Only needed with network access. Security.framework")
		b.line("; asks com.apple.SecurityServer for the system's trust anchors (Codex fails every")
		b.line("; request without it); the keychain files themselves stay hidden unless allowed below.")
		b.line(`(allow mach-lookup (global-name "com.apple.trustd") (global-name "com.apple.trustd.agent") (global-name "com.apple.ocspd") (global-name "com.apple.SystemConfiguration.configd") (global-name "com.apple.SecurityServer"))`)
	}

	b.line("\n; Reading: everything except the hidden directories, which are reopened only where allowed.")
	b.line("(allow file-read*)")
	b.rule("deny file-read*", "subpath", "HIDDEN", p.hidden)
	// Let programs stat a hidden directory itself, as realpath does on the
	// way to a reopened path inside it. Its contents stay unreadable.
	b.rule("allow file-read-metadata", "literal", "HIDDEN_DIR", p.hidden)
	readable := append(append([]string{}, p.read...), p.write...)
	b.rule("allow file-read*", "subpath", "READ", readable)
	b.rule("allow file-read-metadata", "path-ancestors", "READ_PARENT", readable)

	b.line("\n; Writing: only the working directory, the private temporary directory and writable paths.")
	b.rule("allow file-write*", "subpath", "WRITE", p.write)
	// Atomic saves of a writable file go through a sibling such as
	// "state.json.tmp.123" and a rename.
	var files []string
	for _, w := range p.write[1:] { // p.write[0] is Dir
		if fi, err := os.Stat(w); err != nil || !fi.IsDir() {
			files = append(files, w+".")
		}
	}
	b.rule("allow file-read* file-write*", "prefix", "WRITE_FILE", files)

	if len(p.protected) > 0 {
		b.line("\n; Protected paths stay read-only inside writable ones. Their parents up to the")
		b.line("; writable directory can't be renamed or removed either, which would move the")
		b.line("; protected contents out from under these rules.")
		b.rule("deny file-write*", "subpath", "PROTECTED", p.protected)
		b.rule("deny file-write*", "literal", "PROTECTED_PARENT", protectedParents(p.protected, p.write))
	}

	if opt.keychains != "" {
		b.line("\n; The login keychain, for an agent that keeps its login there.")
		b.rule("allow file-read*", "subpath", "KEYCHAINS", []string{opt.keychains})
		b.rule("allow file-read-metadata", "path-ancestors", "KEYCHAINS_PARENT", []string{opt.keychains})
		b.line(`(allow mach-lookup (global-name "com.apple.SecurityServer"))`)
		// Saving an item (a refreshed login) announces the change here.
		b.line(`(allow ipc-posix-shm-read* ipc-posix-shm-write-create ipc-posix-shm-write-data (ipc-posix-name "com.apple.AppleDatabaseChanged"))`)
	}

	b.line("\n; Network: none, apart from what follows.")
	if opt.proxyPort != 0 {
		b.line(fmt.Sprintf(`(allow network-outbound (remote ip "localhost:%d"))`, opt.proxyPort))
	}
	if p.allowLoopback {
		b.line(`(allow network-bind (local ip "localhost:*"))`)
		b.line(`(allow network-inbound (local ip "localhost:*"))`)
		b.line(`(allow network-outbound (remote ip "localhost:*"))`)
	}
	// Unix sockets only inside the sandbox's own writable directories, so
	// language servers and test runners work but sockets of programs
	// outside (ssh-agent, Docker, tmux) stay out of reach.
	b.rule("allow network-bind", "local unix-socket subpath", "SOCKET", p.write)
	b.rule("allow network-outbound", "remote unix-socket subpath", "SOCKET_PEER", p.write)

	return b.String(), b.params
}

// protectedParents lists the directories between each protected path and
// the writable directory it's in, excluding the writable directory's own
// parents (which aren't writable anyway).
func protectedParents(protected, writable []string) []string {
	var out []string
	for _, p := range protected {
		for _, w := range writable {
			if p == w || !within(p, w) {
				continue
			}
			for d := filepath.Dir(p); within(d, w); d = filepath.Dir(d) {
				out = append(out, d)
				if d == w {
					break
				}
			}
		}
	}
	return out
}

// sbpl accumulates a profile and its parameters.
type sbpl struct {
	strings.Builder
	params []string
}

func (b *sbpl) line(s string) {
	b.WriteString(s)
	b.WriteByte('\n')
}

// rule writes "(action (filter (param "NAME_i")) ...)" with one parameter per
// path. A filter of several words, such as "local unix-socket subpath",
// nests: (local unix-socket (subpath (param ...))).
func (b *sbpl) rule(action, filter, name string, paths []string) {
	if len(paths) == 0 {
		return
	}
	words := strings.Fields(filter)
	last := words[len(words)-1]
	prefix := strings.Join(words[:len(words)-1], " ")
	b.WriteString("(" + action)
	for i, p := range paths {
		key := fmt.Sprintf("%s_%d", name, i)
		b.params = append(b.params, key+"="+p)
		match := fmt.Sprintf("(%s (param %q))", last, key)
		if prefix != "" {
			match = fmt.Sprintf("(%s %s)", prefix, match)
		}
		b.WriteString("\n  " + match)
	}
	b.WriteString(")\n")
}

const seatbeltBase = `(version 1)
(deny default)

; Processes. Everything the command starts inherits this sandbox, and it can
; see and signal only processes inside it.
(allow process-exec process-fork)
(allow signal (target same-sandbox))
(allow process-info* (target same-sandbox))

; What most programs read at startup.
(allow sysctl-read
  (sysctl-name "hw.activecpu")
  (sysctl-name "hw.byteorder")
  (sysctl-name "hw.cachelinesize_compat")
  (sysctl-name "hw.cpufamily")
  (sysctl-name "hw.cpufrequency")
  (sysctl-name "hw.cpufrequency_compat")
  (sysctl-name "hw.cputype")
  (sysctl-name "hw.l1dcachesize_compat")
  (sysctl-name "hw.l1icachesize_compat")
  (sysctl-name "hw.l2cachesize_compat")
  (sysctl-name "hw.l3cachesize_compat")
  (sysctl-name "hw.logicalcpu")
  (sysctl-name "hw.logicalcpu_max")
  (sysctl-name "hw.machine")
  (sysctl-name "hw.memsize")
  (sysctl-name "hw.model")
  (sysctl-name "hw.ncpu")
  (sysctl-name "hw.nperflevels")
  (sysctl-name "hw.packages")
  (sysctl-name "hw.pagesize")
  (sysctl-name "hw.pagesize_compat")
  (sysctl-name "hw.physicalcpu")
  (sysctl-name "hw.physicalcpu_max")
  (sysctl-name "hw.tbfrequency_compat")
  (sysctl-name "hw.vectorunit")
  (sysctl-name-prefix "hw.optional.")
  (sysctl-name-prefix "hw.perflevel")
  (sysctl-name "hw.ephemeral_storage")
  (sysctl-name "kern.argmax")
  (sysctl-name "kern.bootargs")
  (sysctl-name "kern.iossupportversion")
  (sysctl-name "kern.ngroups")
  (sysctl-name "security.mac.lockdown_mode_state")
  (sysctl-name "security.mac.sandbox.sentinel")
  (sysctl-name "kern.boottime")
  (sysctl-name "kern.hostname")
  (sysctl-name "kern.maxfilesperproc")
  (sysctl-name "kern.maxproc")
  (sysctl-name "kern.osproductversion")
  (sysctl-name "kern.osrelease")
  (sysctl-name "kern.ostype")
  (sysctl-name "kern.osvariant_status")
  (sysctl-name "kern.osversion")
  (sysctl-name "kern.secure_kernel")
  (sysctl-name "kern.sysv.semmns")
  (sysctl-name "kern.usrstack64")
  (sysctl-name "kern.version")
  (sysctl-name-prefix "machdep.cpu.")
  (sysctl-name "sysctl.proc_cputype")
  (sysctl-name "sysctl.proc_translated")
  (sysctl-name "vm.loadavg")
  (sysctl-name-prefix "kern.proc.pgrp.")
  (sysctl-name-prefix "kern.proc.pid.")
  (sysctl-name-prefix "net.routetable."))
(allow sysctl-write (sysctl-name "kern.grade_cputype"))
(allow iokit-open (iokit-registry-entry-class "RootDomainUserClient"))
(allow ipc-posix-sem)
(allow ipc-posix-shm-read* (ipc-posix-name "apple.shm.notification_center"))
(allow mach-lookup
  (global-name "com.apple.system.opendirectoryd.libinfo")
  (global-name "com.apple.system.opendirectoryd.membership")
  (global-name "com.apple.system.notification_center")
  (global-name "com.apple.system.logger")
  (global-name "com.apple.logd")
  (global-name "com.apple.diagnosticd"))

; Terminals the command opens itself; never the caller's.
(allow pseudo-tty)
(allow file-read* file-write* file-ioctl (literal "/dev/ptmx"))
(allow file-read* file-write* file-ioctl
  (require-all (regex #"^/dev/ttys[0-9]+$") (extension "com.apple.sandbox.pty")))

; Device files every program uses.
(allow file-write-data
  (literal "/dev/null")
  (literal "/dev/zero")
  (literal "/dev/dtracehelper")
  (literal "/dev/stdout")
  (literal "/dev/stderr")
  (subpath "/dev/fd"))
(allow file-ioctl (literal "/dev/dtracehelper"))
`
