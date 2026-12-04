<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
    <img src="docs/assets/logo-light.svg" width="112" height="112" alt="jove logo: a banded planet, like a synthwave sun">
  </picture>
</p>

<h1 align="center">jove</h1>

<p align="center">
  <b>Your coding agents, on your machine.</b><br>
  A local task board for Claude Code, Codex and opencode.<br>
  Queue work, run your agents, and review the results as pull requests.
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT license"></a>
  <img src="https://img.shields.io/badge/platform-macOS%20%7C%20Linux-lightgrey" alt="macOS and Linux">
  <img src="https://img.shields.io/badge/agents-Claude%20Code%20%7C%20Codex%20%7C%20opencode-8A2BE2" alt="Claude Code, Codex, opencode">
  <img src="https://img.shields.io/badge/status-early-orange" alt="Early status">
  <a href="https://x.com/thegrandimam"><img src="https://img.shields.io/badge/follow-%40thegrandimam-black?logo=x" alt="Follow @thegrandimam on X"></a>
</p>

<p align="center">
  <a href="https://tools.grandimam.net/jove/"><b>tools.grandimam.net/jove</b></a> ·
  <a href="#local-and-standalone">Run it locally</a> ·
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

Jove keeps a task board on your machine and hands work to your installed coding
agents. Open the jove app, connect a GitHub repository, and start as many
runners as you like, with the agents and subscriptions you already use. Each
runner works on one task at a time, so several runners on one project work
through its queue in parallel. Results arrive as pull requests for you to
review.

The public website at [tools.grandimam.net/jove](https://tools.grandimam.net/jove/) is an
installation guide. It does not host your board, tasks or sign-in.

Jove is one open-source binary containing the CLI, runner and server, and
everything runs on your computer. The server listens only on a loopback
address and stores its data in SQLite. On a Mac, the jove app starts it for
you.

## Before you start: what jove can and can't see

These are the first questions people ask, so the answers are here up front.
"The server" means the jove server on your computer, which the jove app starts
for you.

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

See [the local setup](#local-and-standalone) to get started.

## Quick start

On a Mac, the jove app is all you need. It runs the server, shows the board,
and runs your runners from the menu bar, without a terminal. Download the DMG
for your Mac from the [latest release](https://github.com/grandimam/jove/releases/latest).
It isn't notarized yet, so the first time you open it, macOS asks you to
allow it in System Settings → Privacy & Security → Open Anyway.

The first time it opens, the app walks you through connecting your own GitHub
App, with the setup code already filled in, and signing in. Then create a
project for your repository and press **Add a runner**, once for each runner
you want.

On Linux, or to work from a terminal, install the CLI: one binary for macOS
and Linux (Intel and ARM). The script checks the download against the
release's checksums. You can also build from source (see
[Development](#development)).

```sh
curl -fsSL https://tools.grandimam.net/jove/install.sh | sh
```

To update later, run `jove update`. It installs the latest release the same
way, checksum included (`--version v0.2.0` picks one).

The machine that runs a runner also needs a coding agent that's installed and
signed in: `claude`, `codex` or `opencode`.

### Local and standalone

Everything runs on one machine. The server listens only on `127.0.0.1`, so
nothing outside your computer can reach it. The jove app starts the server
for you. To start it from a terminal instead:

```sh
jove server        # prints a setup code; keeps its data in ./jove.db
```

Open http://localhost:7070, enter the setup code and press **Create on GitHub**
to connect your own GitHub App. Then, in another terminal:

```sh
jove login
jove runner start -p you/your-repo --agent claude
jove task add "Write tests for the parser" -p you/your-repo
```

Each runner works on one task at a time. For more at once, start more
runners, each in its own terminal with its own name:

```sh
jove runner start -p you/your-repo --agent codex --name second
```

GitHub can't send webhooks to `localhost`, so the server checks your open pull
requests on GitHub every minute instead. Merging one moves its task to done
within a minute.

If the app finds a jove server already running on port 7070 (say one you
started in a terminal), it uses that one and leaves it running when you quit.

To look around the board and CLI without connecting GitHub at all, run
`jove server --dev`. It signs every request in as one user. Tasks can't run in
this mode, because no repository is connected.

## How it works

```
┌──────────────────────── your computer ────────────────────────┐
│                                                               │
│               ┌──────────────────────────────┐                │
│               │  jove server  localhost:7070 │                │
│               │  projects · tasks · board    │                │
│               └───▲──────────▲──────────▲────┘                │
│    claim / status │          │          │   (no credentials)  │
│         ┌─────────┴──┐ ┌─────┴──────┐ ┌─┴──────────┐          │
│         │ runner 1   │ │ runner 2   │ │ runner 3   │          │
│         │ Claude Code│ │ Claude Code│ │ Codex      │          │
│         └─────┬──────┘ └─────┬──────┘ └─────┬──────┘          │
└───────────────┼──────────────┼──────────────┼─────────────────┘
                └─── branch + pull request ───┘ on GitHub
```

- **Runners connect to the server.** Each runner long-polls the server on
  localhost. You can add and remove runners while the server runs. Several
  runners on one project work through its queue in parallel, with the same
  agent or different ones.
- **One task, one runner.** The server picks the task for the runner, so two
  runners never get the same one. High priority first, then oldest.
- **Leases keep work honest.** A runner heartbeats while it works. If it
  crashes, its lease runs out and the task goes back to the queue. Ctrl-C hands
  it back at once.
- **Merged means done.** The server asks GitHub about each open pull request
  every minute. Merged moves the task to done; closed without merging marks it
  failed, for a person to retry.
- **Nobody's quota gets burned behind their back.** A task an agent fails stays
  failed until a person retries it, instead of hopping to the next runner.

More in [docs/design.md](docs/design.md). (Jove is the Roman name for Jupiter;
the runners circling your work are its moons.)

## Features

| | |
|---|---|
| 🖥️ **Desktop app** | On a Mac, one app runs the server, the board and your runners from the menu bar, as many runners per project as you want. |
| 🔐 **Sandbox per task** | On macOS (Seatbelt) and Linux (bubblewrap) the agent can run commands but sees only its clone and an empty home, and reaches only its own servers. Without a sandbox it may only edit files (`--trust-tasks` lets it run commands), and public groups' tasks go elsewhere. [More](docs/sandbox.md) |
| 🔀 **Pull requests, not push access** | Agents work in a fresh clone made with a read-only token that lasts an hour. jove commits the changes on its own branch and opens the pull request; merging it marks the task done within a minute. |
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
| `jove login` · `logout` · `whoami` | Sign this machine in to the local server, approved in the browser |
| `jove server` | Run the server on this computer, if the jove app isn't running it (`--db`, `--addr` on loopback, `--dev`) |
| `jove group create <handle>` · `list` | Groups you own or belong to |
| `jove group invite` · `members` · `role` · `remove` | Manage a group's people |
| `jove project create <owner>/<name>` · `list` | Projects in a group, or under your own handle |
| `jove task add <title>` | Queue a task (`--spec`, `--spec-file`, `--tag`, `--priority`) |
| `jove task list` · `show` · `cancel` · `retry` | Inspect and manage tasks |
| `jove task comment` · `approve` · `request-changes` | Review a task |
| `jove board [owner/project]` | The board, in your terminal |
| `jove runner start -p <owner/project> --agent <claude\|codex\|opencode>` | Work on tasks from this machine, in a sandbox where it has one. Start several, each with its own `--name`, to work on several tasks at once (`--trust-tasks`, `--unsafe-no-sandbox`, `--tags`, `--max-tasks-per-day`, `--max-agent-time-per-day`) |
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
| 7 | Local only: the app runs the server and several runners per project | ✅ |

## Who built it

jove is built and maintained by **Fauzan**, who works on autonomous software
systems. It started from a simple observation: coding agents are now good
enough to take real tasks, and most groups already pay for several that sit
idle. What was missing was a fair way to share the work out while people stay
in charge of what gets merged.

Follow along, ask questions or share what you build with it:

- Website: [grandimam.net](https://grandimam.net)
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

The desktop app (`desktop/`, Electron) is a thin layer over the same pieces,
all of them the `jove` it carries. It starts `jove server`, keeping the data in
the app's own folder (`~/Library/Application Support/jove`). Its window shows
the web app that server serves, and its menu-bar icon starts and stops
runners. If a jove server already answers on :7070 (say from `make run`), it
uses that one instead. `make desktop-dev` opens it with `bin/jove`, and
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
internal/github/   GitHub App setup, sign-in and pull requests
internal/secrets/  encryption for secrets kept at rest
internal/cli/      commands and the terminal board
web/               the web app (React + Vite), and the installation site
desktop/           the desktop app (Electron): the server, the window and the runners
deploy/            the installation site's host: Caddy, setup, deploy and uptime scripts
docs/              design notes
```

</details>

## License

[MIT](LICENSE)

## Public installation site

The public site is a separate static build. It never mounts the app router or
calls the Jove API. The local app build remains `make web`.

```sh
cd web && npm run dev:site   # preview the installation page
make site                   # from the repository root: build dist/site
JOVE_DEPLOY_HOST=ec2-user@<host> JOVE_DEPLOY_KEY=<key.pem> make deploy-site
```

The site is built to live under `/jove/` and is served at
`https://tools.grandimam.net/jove/`. A shared gateway on another host forwards
that path, unchanged, to this site's own host as `jove.origin.grandimam.net`,
where `deploy/Caddyfile.site` serves the static files. It also redirects the
former addresses, `jove.grandimam.dev` and `jove.run`, there with HTTP 308,
preserving paths and query strings. There is no public route to the former
hosted app. Deployment
switches the release symlink and reloads Caddy, with rollback if the HTTPS
check fails. `make deploy` and `make deploy-site` publish the installation
page. A fresh host is set up once with `deploy/setup-site.sh`.

The uptime workflow checks the landing page, installer and certificate;
`make uptime` runs the same checks ([docs/operations.md](docs/operations.md)).
