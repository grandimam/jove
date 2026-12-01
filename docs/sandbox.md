# Sandboxing tasks

Public groups let a maintainer's task run on a stranger's laptop: someone
else's instructions drive the member's coding agent, which has a shell. This
document covers the threat model, what we evaluated and with what evidence,
the design we chose, and exactly how the runner should use it.

**Status.** `internal/sandbox` implements the first layer for macOS
(Seatbelt) and Linux (bubblewrap), with an allowlisting network proxy. It is
not wired into the runner yet; [How the runner should call it](#how-the-runner-should-call-it)
is the plan for that.

## Threat model

**Who attacks.** Whoever writes the task: a maintainer of a public group, or
anyone who can get text into what the agent reads (the repository itself, its
issues, files it downloads). Assume the agent does whatever the task says,
including running any shell command.

**What we protect**, on the member's machine:

1. **Files outside the task.** SSH keys, cloud credentials, other repositories,
   browser profiles, password stores, shell history, the jove runner's own
   token.
2. **The machine's integrity.** Nothing the task does may outlive it:
   no edits to shell profiles, git hooks, the agent's settings or anything
   else that runs later outside the sandbox.
3. **The network.** No reaching services on the member's LAN or loopback, no
   sending data anywhere except what the agent needs.
4. **Other programs.** No controlling other apps (Apple events, the terminal),
   no reading the clipboard or other processes' memory and arguments.

**The one exception** is the agent's own login. The agent can't work without
it, so the agent (and therefore every command it runs) can read it. That makes
the login the most valuable thing a malicious task can reach; see
[Known gaps](#known-gaps-and-follow-ups) for what limits the damage.

**Out of scope for this layer:** kernel or Seatbelt bugs; denial of service
(CPU, memory, disk); what the task does to the repository itself (that's what
review of the pull request is for); a member who turns the sandbox off.

## Where each agent keeps its login

This decides everything else, so it was checked on this machine rather than
assumed. (macOS 26.5.2 on Apple silicon; Claude Code 2.1.333, Codex CLI
0.172.0, opencode 1.18.35.)

| Agent | Login | How we know |
|---|---|---|
| Claude Code, macOS | Keychain item, service `Claude Code-credentials`, account `$USER`. No `~/.claude/.credentials.json` exists. | `security find-generic-password -s "Claude Code-credentials"` (attributes only); the binary runs `security find-generic-password -a <user> -s <service> -w` and `security add-generic-password -U` (from `strings`); [authentication docs](https://code.claude.com/docs/en/authentication) |
| Claude Code, Linux | `~/.claude/.credentials.json`, mode 0600 | authentication docs |
| Claude Code, either | `CLAUDE_CODE_OAUTH_TOKEN`, a one-year token from `claude setup-token`, if set | authentication docs |
| Codex | `~/.codex/auth.json` (mode 0600), or the OS keyring if `cli_auth_credentials_store` says so; `CODEX_HOME` moves it | `ls -la ~/.codex`; [auth docs](https://learn.chatgpt.com/docs/auth); source: [`login/src/auth/storage.rs`](https://github.com/openai/codex/blob/main/codex-rs/login/src/auth/storage.rs) |
| opencode | `~/.local/share/opencode/auth.json` (mode 0600), one entry per provider (here: `opencode-go`, an API key) | `ls -la`; key names read with a script that printed no values |

Two details matter for the design:

- **Claude Code's Keychain entry name ignores `HOME`.** In 2.1.333 the service
  name is `Claude Code-credentials`, plus a `-<hash>` suffix only when
  `CLAUDE_CONFIG_DIR` is set (read from the bundled JavaScript). So the agent
  can run with a throwaway `HOME` and still find its login, but a throwaway
  `CLAUDE_CONFIG_DIR` loses it.
- **Codex follows a symlinked `auth.json` and replaces the target
  atomically**, writing a temporary `.auth-*` file next to it and renaming
  ([`storage_file.rs`](https://github.com/openai/codex/blob/main/codex-rs/login/src/auth/storage_file.rs)).
  Pointing a scratch `CODEX_HOME` at the real file would therefore need the
  real `~/.codex` writable, which would let a task rewrite `config.toml`. The
  runner copies the file instead (below).

## What we evaluated

### The agents' own sandboxes: not enough on their own

All checked with `--help` and the official docs; no agent was run with a
prompt.

- **Codex** has `--sandbox read-only | workspace-write | danger-full-access`
  and a `codex sandbox` command that "runs commands under seatbelt". It
  confines the commands the model runs (Seatbelt on macOS, bubblewrap on
  Linux, per the [sandboxing docs](https://learn.chatgpt.com/codex/sandboxing.md)),
  not the Codex process, and by default allows reading the whole disk.
- **Claude Code** has a sandbox for "shell commands only. Claude's file tools,
  MCP servers, and hooks run outside it." It's off by default; reads are
  allowed everywhere except listed paths; it uses Seatbelt or bubblewrap with
  a proxy ([sandboxing docs](https://code.claude.com/docs/en/sandboxing)).
- **opencode** has permission rules only: "`shell` runs with the host user's
  filesystem, process, and network authority"
  ([permissions docs](https://opencode.ai/docs/permissions/)).

None of them confines the agent process itself, and each is configured by
files the member (or the repository) controls. They're a useful inner layer
for a member's own work, not a boundary against a stranger's task.

They also **can't run inside our sandbox on macOS.** A Seatbelt sandbox that
starts from deny-by-default can't start another one:
`sandbox-exec: sandbox_apply: Operation not permitted`, whatever extra
operations we allowed (`system-mac-syscall`, `mach-lookup`, `system-privilege`,
`file-write*`, `process-info*`, `system*`). So the runner turns the agents'
own sandboxes off and relies on ours. Codex documents
`--dangerously-bypass-approvals-and-sandbox` as "intended solely for running in
environments that are externally sandboxed", which is this case.

### The whole agent in Docker or Podman: not the first layer

Docker Desktop 4.40 happens to be installed and running here; Podman isn't.
Running the agent in a Linux container gives strong isolation, but:

- **Claude Code's macOS login is in the Keychain, which a container can't
  reach.** The member would have to create a `setup-token` or copy
  credentials into the container.
- The agents installed on members' Macs are macOS binaries; a container
  needs Linux builds, installed and updated separately.
- Most members don't have Docker, and Docker Desktop needs a licence in larger
  companies. A sandbox that's usually missing protects no one.

It remains a good stronger tier later, for members who opt in.

### An OS sandbox around the agent process: chosen

Keep the agent the member already has, with its login where it is, and wrap
its process (and so every child) in the operating system's own sandbox:

- **macOS: Seatbelt** through `/usr/bin/sandbox-exec`. Its man page says
  DEPRECATED, but it works on macOS 26. Codex, Claude Code (via
  [sandbox-runtime](https://github.com/anthropic-experimental/sandbox-runtime))
  and Bazel use it through `sandbox-exec`, and Chromium uses the same Seatbelt
  profiles through its API. Detect checks it actually works before relying on
  it.
- **Linux: bubblewrap** (`bwrap`), the unprivileged namespace sandbox behind
  Flatpak, also used by Claude Code and Codex. Packaged by every major
  distribution.

Alternatives considered for Linux:

- **Landlock** needs no extra program, but it has to be applied between fork
  and exec (Go would need a re-exec helper). It allows rather than hides, so
  "everything except the home directory" means listing every other top-level
  directory. Its network rules need kernel 6.7 or later and cover TCP ports
  only, so UDP stays open, and it doesn't hide other processes. It's a good
  addition later, not a replacement.
- **Hand-rolled namespaces** (`unshare` plus mounts) would rebuild bubblewrap,
  less tested.

### Network: a per-run proxy that allows listed hosts

Neither Seatbelt nor bubblewrap can filter by host name. So each run gets its
own HTTP proxy (CONNECT for HTTPS, plus plain `http://`) that only lets
listed hosts through. The sandbox then allows no network except a path to
that proxy:

- macOS: the profile allows outbound connections only to
  `localhost:<proxy port>`.
- Linux: the command gets its own network namespace with only loopback. A
  small relay inside (the jove binary itself, started by bubblewrap) listens
  on `127.0.0.1:3128` and forwards to the proxy's Unix socket, which is
  mounted into the sandbox. This mirrors what Claude Code does with `socat`,
  without needing `socat`.

The usual proxy variables (`HTTPS_PROXY`, `https_proxy`, `ALL_PROXY` and so
on, plus `NODE_USE_ENV_PROXY=1` for Node's fetch) point at the proxy. Programs
that ignore them can't connect at all: the failure is closed. DNS isn't
needed inside, because the proxy resolves names, and on macOS the command
can't reach the DNS resolver's socket either. The proxy refuses allowed names
that resolve only to loopback or link-local addresses (which include cloud
metadata at 169.254.169.254), and dials the addresses it checked. To reach a
local address, list its IP address.

## The design

`internal/sandbox`:

```go
sb, err := sandbox.Detect() // Seatbelt or bubblewrap, checked to work; err wraps ErrUnavailable
err = sb.Run(ctx, sandbox.Spec{
    Dir:            clone,             // read-write; the command starts here
    Command:        []string{"claude", "-p", prompt},
    Env:            env,               // the whole environment; nothing inherited
    Stdin:          nil,
    ReadOnlyPaths:  []string{...},     // reopened inside hidden directories
    WritablePaths:  []string{scratchHome},
    ProtectedPaths: []string{clone + "/.git"}, // read-only even inside Dir
    HiddenPaths:    nil,               // added to DefaultHiddenPaths()
    AllowHosts:     []string{"api.anthropic.com", "platform.claude.com"},
    AllowKeychain:  false,             // macOS only
    AllowLoopback:  false,             // macOS only; Linux loopback is private
    OnDenied:       func(target string) { log("blocked %s", target) },
}, stdout, stderr)
```

Every run also gets a private temporary directory (`TMPDIR`), deleted
afterwards. Cancelling `ctx` kills the command and everything it started.

### macOS: what the Seatbelt profile does

The profile is generated per run. It starts from `(deny default)` and the
base allowances most programs need (process start, a list of `sysctl`
names, user lookups, logging, notifications). Paths go in only as
`sandbox-exec -D` parameters, never as profile text, so no path can change
what the profile means. Then:

- **Reading:** everything, except hidden directories: the home directory,
  `/Users`, `/Volumes`, `/private/var/folders` (every user's temporary and
  cache directories) and `/private/tmp`. `ReadOnlyPaths`, `WritablePaths`,
  `Dir` and the private temporary directory are reopened, and their parent
  directories can be `stat`ed so `realpath` works.
- **Writing:** only `Dir`, the private temporary directory and
  `WritablePaths`. For a writable file, siblings named after it with a dot
  suffix are writable too, so atomic saves work.
- **Protected paths** can't be written. Nor can their parents up to the
  writable directory be renamed or removed, which would otherwise move the
  protected contents to an unprotected path. A test shows that attack
  succeeds without the parent rule.
- **Network:** only the proxy's port, plus `trustd` for certificate checks
  when the network is on. `AllowLoopback` adds every loopback port. Unix
  sockets only inside the writable directories.
- **Keychain** (`AllowKeychain`): read access to `~/Library/Keychains` and
  the `com.apple.SecurityServer` service.
- **Everything else is denied**, which includes Apple events, LaunchServices
  (`open`), the clipboard, other processes, setuid programs and the terminal.
  The command also runs in its own session, so it has no `/dev/tty`.

### Linux: what bubblewrap does

`--unshare-all` (new user, PID, IPC, UTS, cgroup and network namespaces),
`--die-with-parent`, `--new-session`, the whole filesystem read-only, a fresh
`/dev` and `/proc`. Empty directories are mounted over the hidden paths: the
home directory, `/home`, `/root`, `/mnt`, `/media`, `/run` (sockets for
ssh-agent, D-Bus and Docker), `/tmp` and `/var/tmp`. Then readable, writable
and protected paths are mounted back on top, shallowest first. Writes into a
hidden directory land in its empty in-memory replacement and vanish; they
never reach the disk. A hard link to a file outside `Dir` fails, because it
would cross a mount.

### What the tests prove

`GOTOOLCHAIN=local go test -race ./internal/sandbox/...` runs `/bin/sh`
(and, for the network, the test binary as a tiny client, so no `curl` is
needed) inside the real sandbox. It shows that:

- **writes outside Dir are blocked:** a readable directory outside the clone
  and the fake home stay untouched, and so does a file written through a hard
  link;
- **reading a decoy secret in a fake home is blocked**, directly, by listing
  its directory, or through a symlink or hard link in the clone, while the
  "agent login" listed in `ReadOnlyPaths` stays readable;
- **only allowed hosts are reachable:** an allowed local server answers
  through the proxy, a second local server is refused by the proxy (and
  reported to `OnDenied`), connecting straight to either server fails, and
  without `AllowHosts` nothing is reachable. The servers count requests, so
  "refused" means never reached;
- protected paths stay read-only, including against the rename trick, and
  cancelling kills the command.

Tests skip with the reason when Detect finds no sandbox. To check that the
tests catch a broken sandbox, they were run against deliberately broken
versions: permissive profiles on macOS; on Linux, no hidden-path mounts or
`--share-net`. Each break made the matching test fail.

Verified on this Mac and in Debian 12 containers (bubblewrap 0.8.0,
kernel 6.10) as root and as an ordinary user. In an unprivileged container,
bubblewrap can't mount `/proc`, and Detect reports that clearly.

## How the runner should call it

### Detecting, and what to do without a sandbox

Call `sandbox.Detect()` once at startup and report the result to the server
with the runner's other details (`sandbox: seatbelt | bubblewrap | none`).

- **With a sandbox,** run every task in it, the member's own tasks included.
  It costs little, and one code path is easier to trust.
- **Without one,** refuse tasks from public groups. Print why
  (`bubblewrap isn't installed (install the bubblewrap package)`, or that user
  namespaces are turned off) and keep serving the member's own tasks and the
  private groups they chose. A member can override this only with an explicit
  flag such as `jove runner start --unsafe-no-sandbox`, which prints a loud
  warning on every task. The server should also stop assigning public-group
  tasks to runners that report `none`, so an old or modified runner can't
  receive them by accident.

### Per task

1. **Make a task directory** with `os.MkdirTemp("", "jove-task-")` holding
   `clone/` (the working directory) and `home/` (a scratch home, empty).
   Keep `home` outside `clone` so nothing the agent leaves there lands in the
   pull request.
2. **Clone outside the sandbox** with the read-only token, then **remove the
   token** from `.git/config` (or never write it there: pass it with
   `git -c http.extraHeader=...`). Otherwise the agent can read it.
3. **Build the Spec** from scratch; never pass the runner's own environment,
   which may hold its jove token:
   - `Dir: clone`, `WritablePaths: [home]`, `ProtectedPaths: [clone/.git]`
     (the agent mustn't plant hooks or `core.fsmonitor` that the runner's
     own git commands would run; jove opens the pull request, so the agent
     never needs to commit. Tell it so in the prompt.)
   - `Env`: `HOME=<home>`, `USER` and `LOGNAME` (the real user name),
     `LANG`, `TERM=dumb`, `GIT_TERMINAL_PROMPT=0`, and a `PATH` with the
     agent's directory and the system directories. The scratch `HOME` matters:
     with the real home hidden, tools get "operation not permitted" on
     dotfiles, and git treats that as fatal (`fatal: unable to access
     '~/.gitconfig': Operation not permitted`). In an empty home the same
     files are simply missing, which every tool handles.
   - `ReadOnlyPaths`: the agent's program and anything it needs from the
     real home (below). Resolve the agent with `exec.LookPath` and list both
     the link and its target. Version-manager shims (nvm, asdf, mise,
     vite-plus) keep their state under `HOME` and break with a scratch home;
     put the real binaries on `PATH` instead.
   - `AllowHosts`: the agent's hosts (below), plus registries if the
     project allows them.
   - `OnDenied`: log each refused host in the task's output, so a missing
     host is easy to spot.
4. **Run** with `sb.Run(ctx, spec, stdout, stderr)`, where `ctx` is the
   task's context (cancelled on lease loss or cancellation).
5. **Collect the changes without trusting the clone.** Run git with
   `-c core.hooksPath=/dev/null -c core.fsmonitor=false`. Never follow
   symlinks: send a symlink as a symlink, or reject one that points outside
   the clone, or the runner itself would upload `~/.ssh/id_ed25519` for the
   agent. Reject special files, cap sizes, and scan the diff for credential
   material (see [Known gaps](#known-gaps-and-follow-ups)).
6. **Delete the task directory.**

### Claude Code

```go
spec.Command = []string{claudePath, "-p", prompt,
    "--output-format", "stream-json", "--verbose",
    "--permission-mode", "bypassPermissions", // the sandbox is the boundary
    "--strict-mcp-config", "--no-session-persistence"}
spec.ReadOnlyPaths = []string{"~/.local/bin/claude", "~/.local/share/claude"} // native installer; resolve, don't hard-code
spec.AllowHosts = []string{"api.anthropic.com", "platform.claude.com"}         // API, OAuth refresh
spec.Env = append(spec.Env, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1")
```

Don't set `CLAUDE_CONFIG_DIR`, and don't enable Claude Code's own sandbox
(it can't nest). The scratch home means the member's settings, hooks, MCP
servers and `CLAUDE.md` aren't loaded and can't be modified.

The login, by preference:

1. **Token mode (recommended for public groups; required on Linux unless 3
   applies).** The member runs `claude setup-token` once and starts the
   runner with `CLAUDE_CODE_OAUTH_TOKEN` in its environment. The runner
   passes it through in `Env` and never stores it. No Keychain access, no
   refresh during tasks.
2. **Keychain mode (macOS, no setup).** `AllowKeychain: true`, and symlink
   `home/Library/Keychains` to `~/Library/Keychains`. The Security framework
   finds the login keychain through `$HOME`, and without the link the item
   isn't found. Verified: from inside the sandbox the item is found with the
   link and not without it. Two costs:
   - A refreshed login can't be saved. Writing to the Keychain from the
     sandbox needs `~/Library/Keychains` writable, which would let a task
     delete the login keychain, so it stays read-only. A dummy item proved
     writes work only with that directory writable. Claude Code then falls back to
     `home/.claude/.credentials.json`, which is deleted with the task; if the
     refresh token was rotated, the member has to log in again. The runner
     can copy that file back into the Keychain after the run (`security
     add-generic-password -U -a $USER -s "Claude Code-credentials" -w ...`),
     or the member can use token mode.
   - The command can read Keychain items whose access list trusts
     `/usr/bin/security`. That includes Claude Code's own, and probably
     those of other command-line tools that store secrets through it (for
     example `gh`, through go-keyring). This is unverified; we deliberately
     didn't read another tool's secret.
3. **Linux without a token.** Copy `~/.claude/.credentials.json` into
   `home/.claude/` (mode 0600) before the run. After it, if the file changed
   and still parses, copy it back atomically. Unverified.

### Codex

```go
spec.Command = []string{codexPath, "exec",
    "--dangerously-bypass-approvals-and-sandbox", // its Seatbelt can't nest in ours
    "--ephemeral", "--json", "--color", "never", "-C", clone, "-"} // prompt on stdin
spec.ReadOnlyPaths = []string{"~/.local/bin/codex", "~/.codex/packages"} // standalone install; resolve
spec.Env = append(spec.Env, "CODEX_HOME="+home+"/.codex")
spec.AllowHosts = []string{"chatgpt.com", "auth.openai.com", "api.openai.com"}
```

`chatgpt.com` is the API for ChatGPT sign-in (`/backend-api/codex`),
`auth.openai.com` refreshes it, and `api.openai.com` is for API-key users
(from `strings` on the binary).

The login: copy `~/.codex/auth.json` to `home/.codex/auth.json` (mode 0600)
before the run. After it, if the copy changed, check that it parses and that
`tokens.account_id` is unchanged (so a task can't swap in another account),
then atomically replace `~/.codex/auth.json`. A symlink instead of a copy
would need `~/.codex` writable (see above). If the member set
`cli_auth_credentials_store` to `keyring` or `auto`, use `AllowKeychain` and
the Keychains link as for Claude Code (unverified).

### opencode

```go
spec.Command = []string{opencodePath, "run", "--format", "json", "--dir", clone,
    "--auto", prompt} // --auto: approve what isn't denied; the sandbox is the boundary
spec.ReadOnlyPaths = []string{"~/.opencode"} // installer location; resolve
spec.AllowHosts = append(providerHosts, "models.dev")
```

The login: copy `~/.local/share/opencode/auth.json` to
`home/.local/share/opencode/auth.json` before the run, and copy it back
if it changed (only OAuth providers change; API keys don't). The provider
hosts depend on the member's providers: `opencode.ai` for opencode's own
(this machine's `opencode-go`), `api.anthropic.com`, `api.openai.com`,
`openrouter.ai` and so on. opencode may also install provider packages at
run time, which would need `registry.npmjs.org`. That's unverified; don't
give it a writable shared cache, since the member's unsandboxed opencode
would load whatever a task left there.

### Package registries

Off by default; a project setting can add them:
`registry.npmjs.org`; `pypi.org` and `files.pythonhosted.org`;
`proxy.golang.org` and `sum.golang.org`; `crates.io`, `index.crates.io` and
`static.crates.io`. Avoid `github.com` unless the project needs git
dependencies: with it, a task can push data to a repository of its own.

## Known gaps and follow-ups

- **The agent's login can leak through the pull request.** The agent can read
  its login, so a task can tell it to paste the login into a file. Before
  sending the changes, the runner should scan the diff for the login's actual
  strings (it can read the files it copied) and for token patterns
  (`sk-ant-`, `sk-`, JWTs), and refuse to send on a match.
- **Allowed hosts can carry data out.** Anything that accepts uploads works
  with the attacker's own credentials: `npm publish` to the registry, or a push
  if `github.com` is allowed. Keep the list short. The proxy can't inspect
  HTTPS.
- **`trustd` runs outside the sandbox.** When the network is on, macOS fetches
  certificate-revocation and intermediate-certificate URLs on the command's
  behalf, a slow side channel. Go programs need `trustd` for TLS (verified),
  and so probably does Codex, which links `Security.framework`. Claude Code and
  opencode are Bun programs that don't link it (`otool -L`), so a later option
  could leave `trustd` out for them.
- **macOS has no PID namespace.** A process that daemonizes escapes the kill
  on cancel. It stays sandboxed, though, and loses the network when the proxy
  closes.
- **`AllowLoopback` on macOS** reaches every service on the member's
  loopback. Leave it off unless a project's tests need it.
- **Linux: nested user namespaces are allowed inside.** bubblewrap 0.8 adds
  `--disable-userns`, which would shrink the kernel surface.
- **Not verified:** a full prompt run of any agent inside the sandbox (that
  spends quota); only `--version`/`--help` were run inside it, plus the
  Keychain checks. Also unverified: Linux with a real agent; Ubuntu 24.04 and
  later, whose AppArmor restricts unprivileged user namespaces for programs
  without a profile (bubblewrap needs one there; Detect reports the failure if
  it's missing); Intel Macs; older macOS.
- **No resource limits** (CPU, memory, disk, time beyond the lease).
- **`sandbox-exec` is deprecated.** If Apple removes it, Detect reports
  `ErrUnavailable` and public-group tasks stop, which fails safe. A
  Virtualization.framework VM would be the replacement.

## Evidence log

Commands run on this machine (macOS 26.5.2, build 25F84, arm64), with
results:

| What | Command | Result |
|---|---|---|
| Container runtimes | `which docker podman`; `docker version` | Docker Desktop 4.40.0 running; no Podman |
| Seatbelt present | `which sandbox-exec`; `man sandbox-exec` | `/usr/bin/sandbox-exec`, marked DEPRECATED |
| bubblewrap on macOS | `which bwrap` | not found (Linux only) |
| Claude Code login | `security find-generic-password -s "Claude Code-credentials"` (attributes only) | found; no `~/.claude/.credentials.json` |
| Codex, opencode logins | `ls -la ~/.codex ~/.local/share/opencode` | `auth.json` (0600) in each |
| Agent options | `codex --help`, `codex exec --help`, `codex sandbox --help`, `claude --help`, `opencode --help`, `opencode run --help` | as quoted above |
| Nesting | deny-default profile running `sandbox-exec` | `sandbox_apply: Operation not permitted` |
| Keychain reachable | `security find-generic-password` inside the sandbox, with and without `AllowKeychain` and the Keychains link | found only with both |
| Keychain writable | add then delete a dummy `jove-sandbox-probe` item inside the sandbox | refused unless `~/Library/Keychains` is writable |
| Agents start sandboxed | `claude --version`/`--help`, `codex --version`/`exec --help`, `opencode --version`/`run --help` with a scratch home | all start |
| TLS through the proxy | `curl https://registry.npmjs.org/`; Go `http.Get("https://proxy.golang.org/")` | 200 for both; `github.com` (not listed) refused |
| Escapes | `osascript` to Finder and System Events; `open`; `pbpaste`; `ps`; write `/dev/tty`; connect to a Unix socket outside, directly and via a symlink | all refused |
| Links | hard link to a hidden file, and to a read-only file outside `Dir` | `Operation not permitted` |
| Linux | test binary in `node:24-bookworm` with `bubblewrap` 0.8.0, `--privileged`, as root and as a user | all tests pass; unprivileged container: Detect reports bubblewrap can't mount `/proc` |

Reference policies read: Codex's
[`seatbelt_base_policy.sbpl`](https://github.com/openai/codex/blob/main/codex-rs/sandboxing/src/seatbelt_base_policy.sbpl),
[`seatbelt_network_policy.sbpl`](https://github.com/openai/codex/blob/main/codex-rs/sandboxing/src/seatbelt_network_policy.sbpl)
and [`seatbelt.rs`](https://github.com/openai/codex/blob/main/codex-rs/sandboxing/src/seatbelt.rs)
(the `-D` parameter technique and the protected-parent rename problem come
from there); Anthropic's
[sandbox-runtime](https://github.com/anthropic-experimental/sandbox-runtime)
README (proxy design, resolved-address checks, `trustd` caveat).
