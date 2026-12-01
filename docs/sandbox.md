# Sandboxing tasks

Public groups let a maintainer's task run on a stranger's laptop: someone
else's instructions drive the member's coding agent, which has a shell. This
document covers the threat model, what we evaluated and with what evidence,
the design we chose, and exactly how the runner should use it.

**Status: wired in.** `internal/sandbox` implements the first layer for
macOS (Seatbelt) and Linux (bubblewrap), with an allowlisting network proxy,
and the runner runs every task of a real agent in it.
[How the runner calls it](#how-the-runner-calls-it) describes exactly what it
does. Real agents have been run inside it only with `--version` and
`--help`; a stub agent goes through the whole runner path in the tests.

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
- **Network:** only the proxy's port, plus `trustd` and
  `com.apple.SecurityServer` for certificate checks when the network is on.
  `AllowLoopback` adds every loopback port. Unix sockets only inside the
  writable directories.
- **Keychain** (`AllowKeychain`): read access to `~/Library/Keychains`. With
  the network on but without this, `SecurityServer` is reachable but the
  login keychain isn't: `security dump-keychain` on it returns nothing and
  item lookups fail (checked).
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

## How the runner calls it

This is what `jove runner start` does. The code is in `internal/runner`
(`sandbox.go`, `secrets.go`), `internal/runner/agents` (`sandboxed.go`,
`login.go` and each agent's file) and `internal/cli/runner_sandbox.go`.

### Detecting, and what happens without a sandbox

The runner calls `sandbox.Detect()` once at startup and reports the result
when it registers (`api.RegisterRunnerRequest.Sandbox`: `seatbelt`,
`bubblewrap` or `none`, plus `UnsafeNoSandbox`). The server stores both
(migration `0011_runner_sandbox.sql`; runners that registered earlier count
as `none`) and shows them in `jove runner list` and the web app's Runners
view.

- **With a sandbox,** every task of a real agent runs in it, the member's own
  included. It costs little, and one code path is easier to trust.
- **Without one,** the startup message says why (for example `bubblewrap
  isn't installed (install the bubblewrap package)`), real agents keep their
  restricted modes, and tasks from public groups are refused twice over:
  `pickTask` gives a public group's tasks only to runners that report a
  sandbox or `--unsafe-no-sandbox`, and the runner itself fails a claim whose
  `api.Claim.Public` is set. The member's own tasks and private groups' work
  as before.
- **`--unsafe-no-sandbox`** lets a runner without a sandbox take public
  groups' tasks anyway. It prints a boxed warning at startup and a warning on
  every task. With a sandbox it changes nothing (and isn't reported).
- **`--trust-tasks`** now matters only without a sandbox, where it still
  switches the agent to its trusted mode (any command, as the member, with
  the network). In the sandbox the agent may always run commands, so the
  flag changes nothing there; the startup message says so.

### Per task

1. **Make a task directory**, `<work root>/<owner-project-task-attempt>/`
   holding `clone/` (the working directory) and `home/` (a scratch home,
   empty, mode 0700). The work root (`$TMPDIR/jove`) is private to the
   member, and it is added to the hidden paths so no other attempt's files
   are visible. `home` is outside `clone`, so nothing the agent leaves there
   lands in the pull request.
2. **Clone outside the sandbox** with the read-only token. The token goes to
   git as `http.extraHeader` through `GIT_CONFIG_COUNT`, so it is never in
   `.git/config` or on a command line.
3. **Build the Spec** from scratch (`agents.sandboxSpec`):
   - `Dir: clone`, `WritablePaths: [home]`, `ProtectedPaths: [clone/.git]`,
     `HiddenPaths: [work root]`. The prompt also tells the agent it's in a
     sandbox, that `.git` is read-only, and that the network reaches only its
     own API.
   - `Env`: `HOME=<home>`, `USER` and `LOGNAME` (the member's user name),
     `LANG` (the member's, or `en_US.UTF-8`/`C.UTF-8`), `TERM=dumb`,
     `GIT_TERMINAL_PROMPT=0`, `SHELL` (the member's if the sandbox can run
     it, else `/bin/bash`), and a `PATH` of the agent's directory, then the
     member's own `PATH` without relative entries or anything under a hidden
     path (version-manager shims don't work with a scratch home anyway), then
     the system directories. Nothing else from the runner's environment,
     which may hold its jove token, reaches the agent; the agent adds its own
     variables (below).
   - `ReadOnlyPaths`: the agent's program as found on `PATH`, the same link
     with its directory resolved (Seatbelt sees the kernel's path, and the
     link's directory may itself go through a link, as `/var` does on macOS),
     its resolved target, and the agent's install root when the target is
     inside it (`~/.local/share/claude`, `~/.codex/packages`, `~/.opencode`).
     A program installed elsewhere under the home directory that needs more
     than its own file (a Node script under nvm, say) won't start; put the
     real binary on `PATH`.
   - `AllowHosts`: the agent's hosts (below). No package registries yet.
   - `OnDenied`: each refused host is logged once in the task's output
     (`sandbox: blocked a connection to …`), so a missing host is easy to
     spot.
4. **Run** with the task's context, which is cancelled on lease loss or
   cancellation. The agent's output is shown with its login strings and
   anything credential-shaped replaced by `[redacted]`.
5. **Put logins back** (below), then **collect the changes without trusting
   the clone.** Every git command the runner runs sets
   `core.hooksPath=/dev/null` and `core.fsmonitor=false`, after putting back
   the clone's original `.git/config`. Symbolic links and special files are
   handled by the collection code (`workspace.go`), not here.
6. **Check for credentials before sending** (`secrets.go`). The changed
   files, the diff and the summary are searched for the agent's login
   strings (every token-like string in the login files the runner copied,
   the token passed through, a refreshed login left in the scratch home), the
   repository token, and credential-shaped strings: GitHub
   (`ghp_ gho_ ghs_ ghu_ ghr_ github_pat_`), Anthropic (`sk-ant-`), OpenAI
   (`sk-`, requiring the mix of digits and cases real keys have), AWS
   (`AKIA`/`ASIA`), private key headers and jove's own tokens. A
   credential-shaped string that was already in the file at the base commit
   (a test fixture) doesn't count; on any other match the attempt fails with
   a message naming the file, never the secret, and nothing is sent. Error
   messages sent to the server are redacted the same way.
7. **Delete the task directory**, unless `--keep-workdir`.

### Claude Code

```go
spec.Command = []string{claudePath, "--print", "--output-format", "stream-json", "--verbose",
    "--strict-mcp-config", "--permission-mode", "bypassPermissions", // the sandbox is the boundary
    "--no-session-persistence"} // the prompt on stdin
spec.AllowHosts = []string{"api.anthropic.com", "platform.claude.com"} // API, OAuth refresh
spec.Env = append(spec.Env, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1")
```

`CLAUDE_CONFIG_DIR` stays unset and Claude Code's own sandbox stays off (it
can't nest). The scratch home means the member's settings, hooks, MCP
servers and `CLAUDE.md` aren't loaded and can't be modified.

The login, by preference:

1. **Token mode (recommended for public groups; required on Linux unless 3
   applies).** The member runs `claude setup-token` once and starts the
   runner with `CLAUDE_CODE_OAUTH_TOKEN` in its environment. The runner
   passes it through in `Env` and never stores it. `ANTHROPIC_API_KEY` is
   passed through the same way if set. No Keychain access, no refresh during
   tasks.
2. **Keychain mode (macOS, no setup).** `AllowKeychain: true`, and
   `home/Library/Keychains` links to `~/Library/Keychains`. The Security
   framework finds the login keychain through `$HOME`; without the link the
   item isn't found. Two costs:
   - A refreshed login can't be saved to the Keychain from the sandbox
     (writing would need `~/Library/Keychains` writable, which would let a
     task delete it). Claude Code then falls back to
     `home/.claude/.credentials.json`, which goes with the task. The runner
     adds its strings to the secrets it scans for and says that the member
     may have to sign in again, but **doesn't copy it into the Keychain**:
     nothing in it shows it is still the member's account, and a task that
     swapped in its own account would receive the member's later sessions.
   - The command can read Keychain items whose access list trusts
     `/usr/bin/security`. That includes Claude Code's own, and probably
     those of other command-line tools that store secrets through it (for
     example `gh`, through go-keyring). This is unverified; we deliberately
     didn't read another tool's secret.
3. **Linux without a token.** `~/.claude/.credentials.json` is copied into
   `home/.claude/` (mode 0600). After the run, if the copy changed, is still
   JSON and differs only in `accessToken`, `refreshToken` and `expiresAt`, it
   replaces the original atomically. Unverified with a real login.

### Codex

```go
spec.Command = []string{codexPath, "exec",
    "--dangerously-bypass-approvals-and-sandbox", // its Seatbelt can't nest in ours
    "--ephemeral", "--json", "--color", "never", "--cd", clone,
    "--output-last-message", home + "/codex-last-message.txt", "-"} // prompt on stdin
spec.Env = append(spec.Env, "CODEX_HOME="+home+"/.codex")
spec.AllowHosts = []string{"chatgpt.com", "auth.openai.com", "api.openai.com"}
```

`chatgpt.com` is the API for ChatGPT sign-in (`/backend-api/codex`),
`auth.openai.com` refreshes it, and `api.openai.com` is for API-key users
(from `strings` on the binary). The final message is read back without
following links and only from inside the scratch home, so a task can't point
it at a file the agent can't read and have the runner send that as the
summary.

The login: `$CODEX_HOME/auth.json` (or `~/.codex/auth.json`) is copied to
`home/.codex/auth.json` (mode 0600); `config.toml` isn't. After the run, if
the copy changed, the runner reads it without following links (it must be a
regular file really inside the scratch home), checks that it parses and that
`tokens.account_id` and `OPENAI_API_KEY` are unchanged (so a task can't swap
in another account), checks that the member's own file hasn't changed
meanwhile, and replaces it atomically through a temporary file in the same
directory. Anything else is refused and logged, never the values. Without an
`auth.json` (`cli_auth_credentials_store` set to `keyring` or `auto`), macOS
falls back to `AllowKeychain` and the Keychains link as for Claude Code
(unverified); Linux says how to sign in with a file.

### opencode

```go
spec.Command = []string{opencodePath, "run", "--format", "json", "--agent", "build", "--dir", clone} // prompt on stdin
spec.Env = append(spec.Env, "OPENCODE_DISABLE_PROJECT_CONFIG=1",
    `OPENCODE_CONFIG_CONTENT={"permission":{…all "allow"…},"agent":{"build":{"permission":{…}}}}`)
spec.AllowHosts = append([]string{"models.dev"}, providerHosts...)
```

Instead of `--auto`, the runner keeps passing opencode's permissions in
`OPENCODE_CONFIG_CONTENT`, set to allow the shell, the web and subagents,
which is the shape the unsandboxed modes already use; the repository's own
opencode config still isn't loaded.

The login: `$XDG_DATA_HOME/opencode/auth.json` (or
`~/.local/share/opencode/auth.json`) is copied to
`home/.local/share/opencode/auth.json`, and copied back the same way as
Codex's if the only changes are providers' `access`, `refresh` and `expires`
(only OAuth providers change; a changed key, type or set of providers is
refused). The provider hosts come from the logins in that file: `opencode.ai`
for opencode's own (`opencode`, `opencode-go`), `api.anthropic.com`,
`api.openai.com`, `openrouter.ai`, GitHub Copilot's hosts and a few more; a
provider jove doesn't know is named at the start of the task, and its
connections show up as blocked. opencode may also install provider packages
at run time, which would need `registry.npmjs.org`. That's unverified and not
allowed; don't give it a writable shared cache, since the member's
unsandboxed opencode would load whatever a task left there.

### Package registries

Off; a project setting to add them is a follow-up:
`registry.npmjs.org`; `pypi.org` and `files.pythonhosted.org`;
`proxy.golang.org` and `sum.golang.org`; `crates.io`, `index.crates.io` and
`static.crates.io`. Avoid `github.com` unless the project needs git
dependencies: with it, a task can push data to a repository of its own.

## Known gaps and follow-ups

- **A login can still leave in disguise.** The agent can read its login, so
  a task can tell it to paste the login into a file. The runner refuses to
  send the login's exact strings and credential-shaped strings, but not an
  encoded or split copy (base64, reversed, one character per line). For
  Claude Code in Keychain mode the runner never sees the token, so only the
  `sk-ant-` shape protects it.
- **Allowed hosts can carry data out.** Anything that accepts uploads works
  with the attacker's own credentials: `npm publish` to the registry, or a push
  if `github.com` is allowed. Keep the list short. The proxy can't inspect
  HTTPS. opencode's GitHub Copilot provider needs `api.github.com`.
- **Other logins in the environment aren't passed in.** Only
  `CLAUDE_CODE_OAUTH_TOKEN` and `ANTHROPIC_API_KEY` are. A member whose Codex
  or opencode uses an API key from an environment variable rather than its
  login file can't use it in the sandbox yet.
- **`trustd` runs outside the sandbox.** When the network is on, macOS fetches
  certificate-revocation and intermediate-certificate URLs on the command's
  behalf, a slow side channel. Go programs need `trustd` for TLS (verified),
  and Codex needs `trustd` and `com.apple.SecurityServer`: without the latter
  every request it makes fails with "error sending request", which surfaces as
  "workspace routing discovery failed" (verified with codex-cli 0.172.0). Claude Code and
  opencode are Bun programs that don't link it (`otool -L`), so a later option
  could leave `trustd` out for them.
- **macOS has no PID namespace.** A process that daemonizes escapes the kill
  on cancel. It stays sandboxed, though, and loses the network when the proxy
  closes.
- **`AllowLoopback` on macOS** reaches every service on the member's
  loopback. The runner leaves it off.
- **Linux: nested user namespaces are allowed inside.** bubblewrap 0.8 adds
  `--disable-userns`, which would shrink the kernel surface.
- **Not verified:** a full prompt run of any agent inside the sandbox (that
  spends quota); only `--version`/`--help` were run inside it, plus the
  Keychain checks, and a stub agent (a shell script standing in for Claude
  Code) goes through the whole runner path in `internal/runner`'s tests: it
  edits the clone, can't read a decoy key in a fake home, write there or to
  `.git/hooks`, or reach a server that isn't allowed, and its login doesn't
  reach the changes or the output. Also unverified: Linux with a real agent;
  Ubuntu 24.04 and later, whose AppArmor restricts unprivileged user
  namespaces for programs without a profile (bubblewrap needs one there;
  Detect reports the failure if it's missing); Intel Macs; older macOS.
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
