<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
    <img src="docs/assets/logo-light.svg" width="112" height="112" alt="jove logo: a planet with its moons">
  </picture>
</p>

<h1 align="center">jove</h1>

<p align="center">
  <b>Pool your group's coding agents.</b><br>
  Everyone brings their own agent and their own subscription. jove hands out the work<br>
  and brings back pull requests.
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT license"></a>
  <img src="https://img.shields.io/badge/platform-macOS%20%7C%20Linux-lightgrey" alt="macOS and Linux">
  <img src="https://img.shields.io/badge/agents-Claude%20Code%20%7C%20Codex%20%7C%20opencode-8A2BE2" alt="Claude Code, Codex, opencode">
  <img src="https://img.shields.io/badge/status-early-orange" alt="Early status">
</p>

<p align="center">
  <a href="https://jove.run"><b>jove.run</b></a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#features">Features</a> ·
  <a href="#self-hosting">Self-hosting</a> ·
  <a href="docs/design.md">Design</a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/board-dark.png">
    <img src="docs/assets/board-light.png" alt="A jove project board with queued, running, in review and done columns. Two runners are working on tasks.">
  </picture>
</p>

A group of people (friends, a team, an open-source crew) shares a project board.
Each member runs `jove runner` on their own machine with the coding agent they
already use. jove gives each task to a runner with room for it, tracks it while
it runs, and opens a pull request for the group to review.

> **Pool the work, never the credentials.** jove never stores, proxies or shares
> anyone's model login. Each subscription only ever serves its owner, working on
> projects they chose to join.

## Quick start

**1. Install** — one binary for macOS and Linux (Intel and ARM) with the CLI,
the runner and the server. The script verifies the download against the
release's checksums.

```sh
curl -fsSL https://jove.run/install.sh | sh
```

**2. Set up a project** — sign in at [jove.run](https://jove.run) with GitHub,
create a group, connect it to GitHub in its settings, and create a project with
a repository.

**3. Put your machine to work** — with an agent that's installed and signed in
locally. Its login never leaves your machine.

```sh
jove login                                                       # approve in the browser
jove runner start -p weekend-hackers/recipe-app --agent claude   # or codex, opencode
```

**4. Queue tasks** — from the web app, or from the terminal:

```sh
export JOVE_PROJECT=weekend-hackers/recipe-app
jove task add "Add search by ingredient" --tag backend --spec "Users type ingredients…"
jove task add "Fix login crash" --priority high
jove board
```

Each task comes back as a pull request. Approve and merge it, or request
changes and the feedback goes into the next attempt.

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

Every command takes `--json`. `-p owner/project` (or `$JOVE_PROJECT`) picks the
project and `--server` (or `$JOVE_SERVER`) picks the server. Tasks can be named
`owner/project#42` anywhere.

</details>

## Self-hosting

```sh
jove server --addr :7070 --public-url https://jove.example.com
```

On first start the server prints a one-time setup code. Open the server in a
browser, enter the code, and press **Create on GitHub**: jove registers its own
GitHub App and people can sign in. For local development without GitHub,
`jove server --dev` signs every request in as one user.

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
