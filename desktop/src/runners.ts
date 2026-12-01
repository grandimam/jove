import type { ChildProcess } from "node:child_process"
import { EventEmitter } from "node:events"
import fs from "node:fs"
import path from "node:path"
import { type Jove, type ServerRunner, lastLine } from "./jove"
import { runnerName, serverRunnerName, validAgent, validProject } from "./naming"
import type { LocalRunner, StartOptions } from "./types"

// The runners this computer remembers, restarted when the app opens.
export interface RunnerStore {
  load(): StartOptions[]
  save(runners: StartOptions[]): void
}

interface Entry extends LocalRunner {
  proc?: ChildProcess
  log?: fs.WriteStream
  tail: string[] // the last lines jove printed, for the reason it stopped
  forget: boolean // stopping for good, rather than for quitting the app
}

const POLL_MS = 10_000
const STOP_GRACE_MS = 15_000 // a stopping runner hands its task back first
const TAIL_LINES = 20

// RunnerManager runs one `jove runner start` per project and keeps track of
// it. It emits "changed" with the runners whenever one changes.
export class RunnerManager extends EventEmitter {
  private readonly entries = new Map<string, Entry>()
  private pollTimer?: NodeJS.Timeout
  private signingIn?: Promise<void>

  constructor(
    private readonly opts: {
      jove: Jove
      host: string
      logDir: string
      store: RunnerStore
      // signIn signs this computer in, with your approval; the app shows
      // the approval page in its window.
      signIn: () => Promise<void>
    },
  ) {
    super()
  }

  list(): LocalRunner[] {
    return [...this.entries.values()].map(({ project, agent, trustTasks, name, state, error, current }) => ({
      project,
      agent,
      trustTasks,
      name,
      state,
      ...(error ? { error } : {}),
      ...(current ? { current } : {}),
    }))
  }

  // restore starts the runners remembered from last time.
  restore(): void {
    for (const r of this.opts.store.load()) {
      if (validProject(r.project) && validAgent(r.agent)) void this.start(r)
    }
  }

  async start(o: StartOptions): Promise<void> {
    if (!validProject(o.project)) throw new Error(`"${o.project}" isn't a project; it should look like owner/name`)
    if (!validAgent(o.agent)) throw new Error(`unknown agent "${o.agent}"`)
    const old = this.entries.get(o.project)
    if (old) {
      const same = old.agent === o.agent && old.trustTasks === !!o.trustTasks
      if (same && !old.forget && old.state !== "failed" && old.state !== "stopping") return
      await this.stop(o.project) // failed, stopping, or started again with other settings
    }
    const entry: Entry = {
      project: o.project,
      agent: o.agent,
      trustTasks: !!o.trustTasks,
      name: runnerName(this.opts.host, o.project),
      state: "starting",
      tail: [],
      forget: false,
    }
    this.entries.set(o.project, entry)
    this.remember()
    this.changed()

    try {
      await this.ensureSignedIn()
    } catch (err) {
      return this.fail(entry, (err as Error).message)
    }
    if (this.entries.get(o.project) === entry && entry.state === "starting") this.spawn(entry)
  }

  // stop stops a runner for good: it hands its task back and isn't started
  // again when the app opens.
  async stop(project: string): Promise<void> {
    const entry = this.entries.get(project)
    if (!entry) return
    entry.forget = true
    this.remember()
    await this.terminate(entry)
    if (this.entries.get(project) === entry) this.entries.delete(project)
    this.changed()
  }

  // stopAll stops every runner for quitting; they start again next time.
  async stopAll(): Promise<void> {
    clearInterval(this.pollTimer)
    await Promise.all([...this.entries.values()].map((e) => this.terminate(e)))
  }

  logPath(project: string): string | undefined {
    const entry = this.entries.get(project)
    return entry && path.join(this.opts.logDir, `${entry.name}.log`)
  }

  private async ensureSignedIn(): Promise<void> {
    try {
      await this.opts.jove.json(["whoami"])
      return
    } catch {
      // Signed out, or signed in to another server: sign in below. If the
      // server can't be reached, signing in fails and says so.
    }
    this.signingIn ??= (async () => {
      this.setStarting("signing-in")
      try {
        await this.opts.signIn()
      } finally {
        this.setStarting("starting")
        this.signingIn = undefined
      }
    })()
    return this.signingIn
  }

  private setStarting(state: "signing-in" | "starting") {
    for (const e of this.entries.values()) {
      if (e.state === "starting" || e.state === "signing-in") e.state = state
    }
    this.changed()
  }

  private spawn(entry: Entry) {
    const args = ["runner", "start", "-p", entry.project, "--agent", entry.agent, "--name", entry.name]
    if (entry.trustTasks) args.push("--trust-tasks")
    fs.mkdirSync(this.opts.logDir, { recursive: true })
    const log = fs.createWriteStream(path.join(this.opts.logDir, `${entry.name}.log`), { flags: "a" })
    log.write(`\n--- ${new Date().toISOString()} jove ${args.join(" ")}\n`)
    const proc = this.opts.jove.spawn(args)
    entry.proc = proc
    entry.log = log
    entry.error = undefined
    const onData = (chunk: Buffer) => {
      log.write(chunk)
      entry.tail.push(...chunk.toString().split("\n").filter((l) => l.trim()))
      entry.tail.splice(0, Math.max(0, entry.tail.length - TAIL_LINES))
    }
    proc.stdout?.on("data", onData)
    proc.stderr?.on("data", onData)
    proc.on("error", (err) => this.fail(entry, `couldn't start jove: ${err.message}`))
    proc.on("exit", (code, signal) => this.exited(entry, code, signal))
    this.schedulePoll(1500)
  }

  private exited(entry: Entry, code: number | null, signal: NodeJS.Signals | null) {
    entry.proc = undefined
    entry.log?.end()
    entry.log = undefined
    if (entry.forget || entry.state === "stopping" || this.entries.get(entry.project) !== entry) return
    // The runner retries when the server can't be reached, so it exits only
    // for a reason worth showing: signed out, replaced by a runner with the
    // same name, or a setup problem such as the agent not being installed.
    this.fail(entry, lastLine(entry.tail.join("\n")) || `jove exited (${code ?? signal})`)
  }

  private fail(entry: Entry, error: string) {
    if (this.entries.get(entry.project) !== entry) return
    entry.state = "failed"
    entry.error = error
    entry.current = undefined
    this.changed()
  }

  // terminate sends the runner Ctrl-C, which hands its task back to the
  // queue, and kills it if it hasn't exited after the grace period.
  private terminate(entry: Entry): Promise<void> {
    const proc = entry.proc
    if (!proc || proc.exitCode !== null) return Promise.resolve()
    entry.state = "stopping"
    this.changed()
    return new Promise((resolve) => {
      const kill = setTimeout(() => proc.kill("SIGKILL"), STOP_GRACE_MS)
      proc.once("exit", () => {
        clearTimeout(kill)
        resolve()
      })
      proc.kill("SIGINT")
    })
  }

  private remember() {
    this.opts.store.save(
      [...this.entries.values()].filter((e) => !e.forget).map(({ project, agent, trustTasks }) => ({ project, agent, trustTasks })),
    )
  }

  private changed() {
    this.emit("changed", this.list())
  }

  // The server knows whether each runner is online and what it's working
  // on; `jove runner list` asks it.
  private schedulePoll(delay = POLL_MS) {
    clearTimeout(this.pollTimer)
    this.pollTimer = setTimeout(() => void this.poll(), delay)
  }

  private async poll() {
    const live = [...this.entries.values()].filter((e) => e.proc)
    if (live.length === 0) return
    try {
      const remote = await this.opts.jove.json<ServerRunner[]>(["runner", "list"])
      this.applyServerState(remote)
    } catch {
      // Unreachable for now; the runner itself retries. Ask again later.
    } finally {
      this.schedulePoll()
    }
  }

  applyServerState(remote: ServerRunner[]) {
    const byName = new Map(remote.map((r) => [serverRunnerName(r.name), r]))
    let changed = false
    for (const e of this.entries.values()) {
      if (!e.proc || e.state === "stopping") continue
      const r = byName.get(e.name)
      const state = r?.online ? "running" : "starting"
      const current = r?.online ? r.current || undefined : undefined
      if (state !== e.state || current !== e.current) {
        e.state = state
        e.current = current
        changed = true
      }
    }
    if (changed) this.changed()
  }
}
