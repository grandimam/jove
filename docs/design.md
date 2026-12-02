# jove design

This is the target design. The roadmap in the README tracks what is built so far.

Everything runs on one computer: the jove server, listening only on a
loopback address, and any number of runners. On a Mac the desktop app starts
the server and the runners; from a terminal they're `jove server` and
`jove runner start`.

## The one rule: pool the work, never the credentials

A group's members each bring their own agent and their own subscription.
A subscription only ever serves its owner, running tasks from projects that
owner has joined and chosen to serve. jove never stores, proxies or shares
anyone's model credentials.

This is a hard constraint, not a preference. Consumer AI subscriptions forbid
account sharing, and Anthropic explicitly forbids using Claude Free/Pro/Max
OAuth tokens outside Claude Code and Claude.ai. A design that pools logins
would get members' accounts banned and would make the server a store of
everyone's account tokens.

For the same reason, jove has no credits or trading of capacity between
strangers. "I'm a member of this project and my agent works on it" is
contributing; "I earn credits by running strangers' tasks on my subscription"
is reselling access to an account.

Pay-as-you-go API keys are different: they are meant for programmatic use.
A later optional "project budget" lane may let members contribute API keys
with hard spending caps.

## Vocabulary

| Word | Meaning |
|---|---|
| **user** | A person, identified by a handle (`aisha`). |
| **group** | People working together (`weekend-hackers`). Has members with roles. |
| **project** | A repo and its task board, owned by a group or a user (`weekend-hackers/recipe-app`). |
| **task** | A unit of work with a spec, numbered per project (`recipe-app#42`). |
| **runner** | A `jove runner` process that claims and runs tasks, one at a time. A project can have several. |

Users and groups share one namespace of handles, so `/<handle>` always
resolves to exactly one thing.

## Runners find the server, not the other way round

The server never connects to a runner. Each runner connects to the server
on localhost and long-polls, so runners are plain processes you start and
stop whenever you like, as many as you like:

```
 runner                                server
   │── GET /next-task?wait=30s ─────────▶│  held open…
   │◀── 204 nothing yet ─────────────────│  (after 30s)
   │── GET /next-task?wait=30s ─────────▶│
   │◀── 200 task #2, lease 30 min ───────│  (as soon as one fits)
   │── POST /tasks/2/heartbeat ─────────▶│  extends the lease
   │── POST /tasks/2/done (PR #13) ─────▶│
```

- Each poll doubles as a check-in: "alive, idle, 40% headroom".
- The server picks the task for the runner, so two runners never claim the
  same task. Claiming is one conditional update (`WHERE status = 'queued'`).
- A runner that stops heartbeating loses its lease and the task is requeued.
- A task canceled while running is reported to the runner on its next
  heartbeat.

Long-polling over plain HTTP is easy to debug with `curl`. WebSockets can
come later if the server needs to push to a runner in the middle of a task.

Details that matter:

- **Runner identity.** `jove runner start` registers the runner by name
  (`aisha/macbook`) and gets its own token; the server stores only a hash.
  Starting a runner with the same name again replaces the token, shutting
  out the old process, and requeues whatever it held.
- **Several runners per project.** A runner works on one task at a time, so
  more runners means more tasks at once. The desktop app names a project's
  runners after the computer and the project: `laptop-alice-app`, then
  `laptop-alice-app-2`, and so on.
- **Leases.** A claim lasts one lease (60s by default); heartbeats every
  third of a lease renew it. A task whose lease runs out three times fails.
- **Failure doesn't retry by itself.** If an agent fails a task, the task
  fails rather than moving to another member's runner: a task one agent
  failed will often fail again, and people's quota is theirs to spend. A
  person can `jove task retry` it.
- **Presence.** A runner is online while it has a poll open, or within two
  heartbeat intervals of its last heartbeat. A crashed runner drops off the
  board within seconds rather than minutes.
- **Merged pull requests.** GitHub can't deliver webhooks to localhost, so
  the server asks GitHub about each open pull request jove opened, every
  minute. Merged moves its task to done; closed without merging fails it,
  for a person to retry; reopened puts it back in review.

## Trust, from the outside in

1. **Groups are walls.** Every query is scoped to the caller's groups. A
   non-member gets "not found" for a private group's projects, so private
   groups don't leak.
2. **Roles.**

   | | add tasks | run tasks | create projects | cancel others' tasks |
   |---|---|---|---|---|
   | owner | ✓ | ✓ | ✓ | ✓ |
   | maintainer | ✓ | ✓ | ✓ | ✓ |
   | member | ✓ | ✓ | | |
   | contributor | | ✓ | | |
   | requester | ✓ | | | |

3. **Runner consent.** Each person decides which projects their runner serves
   and whose tasks it accepts: anyone, maintainers only, or "ask me first".
4. **Sandbox.** A task is someone else's instructions driving an agent with a
   shell. Each task runs in a throwaway container that can see only a fresh
   clone of the repo, with an outbound network allowlist (the model API and
   the git host). The sandbox ships before real agents run other people's
   tasks.

## Fairness

The server picks each runner's next task (`internal/store/scheduling.go`).
The rules, in order:

1. **Reach.** Only projects the runner serves, in groups where its owner can
   still run tasks.
2. **Tags.** A runner started with `--tags frontend,go` takes only tasks
   sharing one of its tags, plus untagged tasks. Untagged tasks need nothing
   special, and if tagged runners skipped them, untagged work could wait with
   no one to take it; `--include-untagged=false` opts out. A runner without
   tags takes any task.
3. **Caps.** Each member protects their own subscription with
   `--max-tasks-per-day` and `--max-agent-time-per-day`. Both count the
   attempts the runner started in the last 24 hours (rolling, not calendar
   days), agent time in full. A runner at a cap gets no task and shows as
   resting until the cap lifts; a held poll wakes then. Caps are checked
   before a claim, so the task that reaches one still finishes. Only the
   runner's owner sees its caps; everyone sees that it's resting.
4. **Priority.** High, then normal, then low.
5. **Turns.** Within a priority, the requester (task creator) whose tasks in
   that project were claimed least recently goes next; someone never served
   goes first. One person queueing 50 tasks takes turns with everyone else.
6. **Age.** Each requester's oldest task first.

A group's owners can also cap how many tasks one person may have queued at
once in each project.

Later: a runner runs its owner's own tasks first. Contribution is
recognized, not paid.

## Sign-in

People sign in with GitHub, through one GitHub App per jove server that does
both jobs: identity now, and repository access later.

- **Setup.** A fresh server prints a one-time setup code to its log. Whoever
  can read the log opens the server, enters the code and presses Create on
  GitHub (the manifest flow); jove stores the App's credentials encrypted
  with a key kept beside the database. The code then stops working. The
  desktop app, which starts the server, has it also write the code to a file
  only you can read (`--setup-code-file`), and opens the setup page with the
  code filled in.
- **Browsers** get a session cookie (HttpOnly, SameSite=Lax, 30 days). Writes
  that ride on the cookie must carry an `X-Jove-Client` header, which other
  sites can't add, so cross-site requests can't act as you.
- **The CLI and runners** use `jove login`: the CLI shows a code, you approve
  it at /activate while signed in, and the CLI receives its own revocable
  token.
- **Handles** come from the GitHub login, lowercased; if it's taken or
  reserved, jove adds a number.
- **Groups** have a primary owner: whoever created them.

## Storage

SQLite (pure-Go driver, single connection, WAL): one file on your computer,
with the key that encrypts the secrets in it beside it. The desktop app
keeps both in its own folder; `jove server` puts them where `--db` says.

Timestamps are unix milliseconds. Every change writes a row to `events`,
which feeds task history now and an audit log later.
