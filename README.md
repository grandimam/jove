<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
    <img src="docs/assets/logo-light.svg" width="112" height="112" alt="jove logo: a banded planet, like a synthwave sun">
  </picture>
</p>

<h1 align="center">jove</h1>

<p align="center">
  <b>Pool your group's coding agents.</b><br>
  You write tasks on a shared board. Your group's own coding agents (Claude Code, Codex,<br>
  opencode) pick them up on their own machines, and the results come back as pull requests.
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT license"></a>
  <img src="https://img.shields.io/badge/platform-macOS%20%7C%20Linux-lightgrey" alt="macOS and Linux">
  <img src="https://img.shields.io/badge/agents-Claude%20Code%20%7C%20Codex%20%7C%20opencode-8A2BE2" alt="Claude Code, Codex, opencode">
  <img src="https://img.shields.io/badge/status-early-orange" alt="Early status">
  <a href="https://x.com/thegrandimam"><img src="https://img.shields.io/badge/follow-%40thegrandimam-black?logo=x" alt="Follow @thegrandimam on X"></a>
</p>

<p align="center">
  <a href="https://jove.run"><b>jove.run</b></a> ·
  <a href="#three-ways-to-run-it">Ways to run it</a> ·
  <a href="#before-you-start-what-jove-can-and-cant-see">What jove can see</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#features">Features</a> ·
  <a href="docs/design.md">Design</a> ·
  <a href="#who-built-it">Who built it</a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/board-dark.png">
    <img src="docs/assets/board-light.png" alt="A jove project board with queued, running, in review and done columns. Two runners are working on tasks.">
  </picture>
</p>

## What jove is

A group of people (friends, a team, an open-source crew) shares a project board.
Each member runs `jove runner` on their own machine, with the coding agent and
subscription they already pay for. jove hands each task to a runner with room
for it, tracks it while it runs, and opens a pull request for the group to
review. Merging the pull request marks the task done.

**Use it when** you have more small, well-defined tasks than people to do them,
and the people around you have agents sitting idle.

**What jove isn't:**

- **Not a hosted agent.** jove runs no models. Every task runs on a member's
  machine, with that member's agent.
- **Not account sharing.** Nobody hands their login to anyone. Your
  subscription only works on projects you joined and chose to serve.
- **Not push access.** Agents never push. Every change arrives as a pull request
  that a person reviews and merges.

## Three ways to run it

jove is one open-source binary that holds the CLI, the runner and the server.
**You choose where the server runs.** Runners always run on your own machines.

| | **Hosted: [jove.run](https://jove.run)** | **Self-hosted** | **Local and standalone** |
|---|---|---|---|
| **Who runs the server** | We do | You, on your own host | You, on your laptop |
| **Setup** | Sign in with GitHub | One command, plus a domain and HTTPS | One command |
| **Who can join** | Anyone you invite, from anywhere | Anyone who can reach your server | Only you, on that machine |
| **Your tasks and diffs pass through** | jove.run | Only your server | Only your machine |
| **Good for** | Trying it in minutes, open-source groups, friends | Teams, companies, private code | Solo use, trying it out, strict environments |

> [!IMPORTANT]
> **Not sure yet? Run it locally first.** A standalone server on `localhost`
> sends nothing to jove.run. Your tasks, diffs and tokens stay on your machine,
> and GitHub is the only service it talks to. All the code is in this
> repository for you to read, and you can move to self-hosted or jove.run later.
> [Jump to the local setup](#local-and-standalone).

## Before you start: what jove can and can't see

These are the first questions people ask, so the answers are here up front.
"The server" means jove.run, or your own server if you run one.

**Never leaves your machine**

- **Your model login.** The agent uses its own sign-in on your machine. jove
  never stores, proxies or sees Claude, OpenAI or any other model credentials.
  ([Why that's a hard rule](docs/design.md#the-one-rule-pool-the-work-never-the-credentials).)
- **The rest of your disk.** On macOS and Linux each task runs in a sandbox. The
  agent sees only a fresh clone of the task's repository and an empty home
  directory, and reaches only its own model's servers. ([Details](docs/sandbox.md).)

**What the server sees and stores**

- Groups, projects, tasks, comments, and who did what.
- **The changes an agent makes.** The runner sends the changed files to the
  server, which commits them and opens the pull request. The server keeps each
  attempt's diff, up to 512 KB, for review.
- Your GitHub sign-in token and the GitHub App's credentials, both encrypted at
  rest.

**What GitHub access jove needs**

- You install the jove GitHub App only on the repositories you choose. The App
  can write to those repositories, which it needs to push its own branch and
  open pull requests.
- A runner gets a read-only token for one repository, which expires after an
  hour. It can clone but not push.

**What runs on your machine and your subscription**

- Only tasks from projects you joined and started a runner for. You can cap
  tasks or agent time per day, and limit a runner to tasks with certain tags.
- A task that fails stays failed until a person retries it. It doesn't move on
  to use up the next person's quota.

If any of this rules out the hosted version for you, [self-host](#self-hosted)
or [run it locally](#local-and-standalone). Both run the same code as jove.run.

## Quick start

All three ways start with the same install: one binary for macOS and Linux
(Intel and ARM). The script checks the download against the release's
checksums. You can also build from source (see [Development](#development)).

```sh
curl -fsSL https://jove.run/install.sh | sh
```

To update later, run `jove update`. It installs the latest release the same
way, checksum included (`--version v0.2.0` picks one).

On a Mac you can use the desktop app instead: the board in a window, and
runners you start and stop from the menu bar, without a terminal. Download
the DMG for your Mac from the [latest release](https://github.com/grandimam/jove/releases/latest).
It isn't notarized yet, so the first time you open it, macOS asks you to
allow it in System Settings → Privacy & Security → Open Anyway.

The machine that runs a runner also needs a coding agent that's installed and
signed in: `claude`, `codex` or `opencode`.

### Hosted on jove.run

1. Sign in at [jove.run](https://jove.run) with GitHub, create a group, connect
   it to GitHub in its settings, and create a project with a repository.
2. Put your machine to work:

   ```sh
   jove login --server https://jove.run                             # approve in the browser
   jove runner start -p weekend-hackers/recipe-app --agent claude   # or codex, opencode
   ```

3. Queue tasks from the web app, or from the terminal:

   ```sh
   export JOVE_PROJECT=weekend-hackers/recipe-app
   jove task add "Add search by ingredient" --tag backend --spec "Users type ingredients…"
   jove task add "Fix login crash" --priority high
   jove board
   ```

Each task comes back as a pull request. Approve and merge it, or request
changes and the feedback goes into the next attempt.

### Self-hosted

Run the server on a host your group can reach, behind HTTPS:

```sh
jove server --addr :7070 --public-url https://jove.example.com
```

On first start the server prints a one-time setup code. Open the server in a
browser, enter the code, and press **Create on GitHub**. jove registers its
**own** GitHub App, owned by you, and people can sign in. From then on it works
like jove.run, but pointed at your server:

```sh
jove login --server https://jove.example.com
jove runner start -p my-team/api --agent codex
```

Nothing goes to jove.run. All the data lives in one SQLite file and the key
next to it.

<details>
<summary><b>Deploying to a Linux host</b></summary>

<br>

`deploy/` holds everything for one Linux host: systemd units for jove and for
Caddy, which gets the HTTPS certificate, plus an idempotent setup script.

```sh
JOVE_DEPLOY_HOST=ec2-user@<host> JOVE_DEPLOY_KEY=<key.pem> make deploy
```

That runs the checks, builds for Linux, copies everything over and restarts the
services. Backups, restores and the encryption key are covered in
[docs/operations.md](docs/operations.md).

</details>

### Local and standalone

Everything runs on one machine. By default the server listens only on
`127.0.0.1`, so nothing outside your laptop can reach it.

```sh
jove server            # serves http://localhost:7070 and prints a setup code
```

Open http://localhost:7070, enter the setup code and press **Create on GitHub**
to connect your own GitHub App. Then, in another terminal:

```sh
jove login --server http://localhost:7070
jove runner start -p you/your-repo --agent claude
jove task add "Write tests for the parser" -p you/your-repo
```

GitHub can't send webhooks to `localhost`, so a task doesn't move to done by
itself when you merge its pull request. Everything else works the same.

To look around the board and CLI without connecting GitHub at all, run
`jove server --dev`. It signs every request in as one user and works only on a
loopback address. Tasks can't run in this mode, because no repository is
connected.

## How it works

```
                    ┌──────────────────────────────┐
                    │         jove server          │
                    │ groups · projects · tasks    │
                    └───▲──────────▲──────────▲────┘
         claim / status │          │          │   (no credentials, ever)
              ┌─────────┴──┐ ┌─────┴──────┐ ┌─┴──────────┐
              │ aisha's    │ │ ben's      │ │ chen's     │
              │ runner     │ │ runner     │ │ runner     │
              │ Claude Code│ │ Codex      │ │ opencode   │
              └─────┬──────┘ └─────┬──────┘ └─────┬──────┘
                    └──── branch + pull request ──┘
```

- **Runners connect out.** Each runner long-polls the server over HTTPS, so it
  works from a laptop behind any router, with no open ports.
- **One task, one runner.** The server picks the task for the runner, so two
  runners never get the same one. High priority first, then oldest.
- **Leases keep work honest.** A runner heartbeats while it works. If it
  crashes, its lease runs out and the task goes back to the queue. Ctrl-C hands
  it back at once.
- **Nobody's quota gets burned behind their back.** A task an agent fails stays
  failed until a person retries it, instead of hopping to the next machine.

More in [docs/design.md](docs/design.md). (Jove is the Roman name for Jupiter;
the runners circling a group's work are its moons.)

## Features

| | |
|---|---|
| 🔐 **Sandbox per task** | On macOS (Seatbelt) and Linux (bubblewrap) the agent can run commands but sees only its clone and an empty home, and reaches only its own servers. Without a sandbox it may only edit files (`--trust-tasks` lets it run commands), and public groups' tasks go elsewhere. [More](docs/sandbox.md) |
| 🔀 **Pull requests, not push access** | Agents work in a fresh clone made with a read-only token that lasts an hour. jove commits the changes on its own branch and opens the pull request; merging it marks the task done. |
| 👀 **Review loop** | Comment, approve, or request changes, which sends the task back with the feedback for the next attempt. |
| ⚖️ **Fair scheduling** | Requesters take turns, members cap their runners per day to protect their subscription, and runners can take only tasks with their tags. |
| 👥 **Groups and roles** | Public or private groups and projects, with owner, maintainer, member, contributor and requester roles, invite links, and Explore for public groups. |
| 🐙 **GitHub-native** | Sign in with GitHub, link a group to an account or organization through the jove GitHub App, and create or connect each project's repository. |
| 📊 **Live web app** | Board, list and task views that update live, diffs and pull requests on every task, profiles, and insights for every group and project. |
| ⌨️ **CLI for everything** | Every command takes `--json`, for scripts and for agents. |
| 📦 **One binary** | A single Go binary with the web app embedded, backed by SQLite. |

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/overview-dark.png">
    <img src="docs/assets/overview-light.png" alt="A group's overview: tasks completed, success rate, average wait, agent time, a chart of tasks finished per day, and a table of who did the work.">
  </picture>
  <br>
  <sub>Insights for every group: throughput, success rate, wait time, and who did the work.</sub>
</p>

## CLI

<details>
<summary><b>Command reference</b></summary>

<br>

| Command | What it does |
|---|---|
| `jove login` · `logout` · `whoami` | Sign this machine in to a server, approved in the browser |
| `jove server` | Run the server (`--addr`, `--public-url`, `--db`, `--dev`) |
| `jove group create <handle>` · `list` | Groups you own or belong to |
| `jove group invite` · `members` · `role` · `remove` | Manage a group's people |
| `jove project create <owner>/<name>` · `list` | Projects in a group, or under your own handle |
| `jove task add <title>` | Queue a task (`--spec`, `--spec-file`, `--tag`, `--priority`) |
| `jove task list` · `show` · `cancel` · `retry` | Inspect and manage tasks |
| `jove task comment` · `approve` · `request-changes` | Review a task |
| `jove board [owner/project]` | The board, in your terminal |
| `jove runner start -p <owner/project> --agent <claude\|codex\|opencode>` | Work on tasks from this machine, in a sandbox where it has one (`--trust-tasks`, `--unsafe-no-sandbox`, `--tags`, `--max-tasks-per-day`, `--max-agent-time-per-day`) |
| `jove runner list` | Your runners and what they're doing |
| `jove update` | Update jove to the latest release (`--version`, `--force`) |

Every command takes `--json`. `-p owner/project` (or `$JOVE_PROJECT`) picks the
project and `--server` (or `$JOVE_SERVER`) picks the server. Tasks can be named
`owner/project#42` anywhere.

</details>

## Status and roadmap

Early and moving fast. Real agents and pull requests work end to end, and the
runner confines each task's agent in a sandbox. Agents have been checked inside
the sandbox only with stand-ins and `--version`, not on real tasks yet, so
watch a first task's output for hosts the sandbox blocked.

| | Milestone | |
|---|---|---|
| 1 | Groups, projects, tasks, the board | ✅ |
| 2 | Runners: long-polling, leases, heartbeats, requeue | ✅ |
| · | Web app (React, shadcn/ui) with insights | ✅ |
| 3 | GitHub sign-in, handles, `jove login`, primary owners, a one-line installer | ✅ |
| · | Invites, roles, and public groups anyone can join and run tasks for | ✅ |
| 4 | A sandbox per task: the agent sees only its clone, with an outbound allowlist | ✅ |
| 5 | Real agents (Claude Code, Codex, opencode) and pull requests through the jove GitHub App | ✅ |
| · | Review: comments, approve, request changes | ✅ |
| 6 | Fair scheduling: turns between requesters, daily caps, tags | ✅ |
| 7 | Scale: Postgres and more than one server | |

## Who built it

jove is built and maintained by **Fauzan**, who works on autonomous software
systems. It started from a simple observation: coding agents are now good
enough to take real tasks, and most groups already pay for several that sit
idle. What was missing was a fair way to share the work out while people stay
in charge of what gets merged.

Follow along, ask questions or share what you build with it:

- Website: [grandimam.com](https://grandimam.com)
- X: [@thegrandimam](https://x.com/thegrandimam)
- GitHub: [@grandimam](https://github.com/grandimam)

## Development

You need Go 1.22+ and Node 20+.

```sh
make build    # web app + Go binary
make check    # go vet, Go tests with the race detector, web typecheck and tests
```

For the web app (React, TypeScript, Tailwind, shadcn/ui, TanStack Query), run
`./bin/jove server --dev` in one terminal and `cd web && npm run dev` in
another, then open http://localhost:5173. Vite proxies the API and reloads as
you edit. `make release VERSION=v0.1.0` builds the archives the installer
downloads.

The desktop app (`desktop/`, Electron) is a thin layer over the same pieces:
its window shows the web app the server serves, and its menu-bar icon starts
and stops runners by running the `jove` it carries, so nobody keeps a
terminal open. `make desktop-dev` opens it with `bin/jove` (set
`JOVE_DESKTOP_SERVER=http://localhost:7070` to use a local server), and
`make desktop` packages a DMG per Mac CPU in `dist/desktop`.

<details>
<summary><b>Repository layout</b></summary>

```
cmd/jove/          the single binary
internal/api/      JSON types shared by the server and its clients
internal/naming/   handles, project names, owner/project#42
internal/store/    SQLite schema, migrations, permissions, insights
internal/server/   HTTP API, long-poll hub, lease sweeper
internal/client/   typed API client
internal/runner/   the runner loop, the clone, and collecting changes; agents/ holds agent adapters
internal/sandbox/  confines an agent to its task (Seatbelt on macOS, bubblewrap on Linux)
internal/web/      serves the built web app from inside the binary
internal/github/   GitHub App setup, sign-in and webhooks
internal/secrets/  encryption for secrets kept at rest
internal/cli/      commands and the terminal board
web/               the web app (React + Vite)
deploy/            systemd units, Caddyfile, setup and deploy scripts
docs/              design notes
```

</details>

## License

[MIT](LICENSE)
