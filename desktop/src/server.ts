import type { ChildProcess } from "node:child_process"
import { EventEmitter } from "node:events"
import fs from "node:fs"
import path from "node:path"
import { type Jove, lastLine } from "./jove"

// The jove server this app runs on this computer. Everything else (the
// window, the runners, the CLI) talks to it at http://localhost:7070.
//
//   starting  looking for one, starting one, or starting it again after it stopped
//   running   the app started it, and stops it when you quit
//   attached  one was already running (say from `jove server` in a
//             terminal), so the app uses it and leaves it running
//   failed    it couldn't start, or kept stopping; error says why
//   stopped   the app stopped it to quit
export type ServerState = "starting" | "running" | "attached" | "failed" | "stopped"

export interface ServerStatus {
  state: ServerState
  url: string
  error?: string
}

// What answers on the port: a jove server, another program, or nothing.
export type Probe = "jove" | "other" | "none"

export interface ServerTiming {
  pollMs: number // between health checks while it starts
  startTimeoutMs: number // how long a start may take before it counts as failed
  backoffMs: number[] // waits before starting it again after it stopped, growing
  maxFailures: number // stops within failureWindowMs before giving up
  failureWindowMs: number
  stopGraceMs: number // how long it gets to shut down before it's killed
}

const TIMING: ServerTiming = {
  pollMs: 250,
  startTimeoutMs: 20_000,
  backoffMs: [1000, 2000, 5000, 10_000, 30_000],
  maxFailures: 5,
  failureWindowMs: 60_000,
  stopGraceMs: 10_000,
}

const TAIL_LINES = 20

export class LocalServer extends EventEmitter {
  private state: ServerState = "stopped"
  private error?: string
  private proc?: ChildProcess
  private tail: string[] = []
  private failures: number[] = [] // when it stopped on its own, recently
  private respawnTimer?: NodeJS.Timeout
  private quitting = false
  private generation = 0 // bumped by each start, so a stale wait gives up
  private readonly timing: ServerTiming

  constructor(
    private readonly opts: {
      jove: Jove
      url: string // http://localhost:7070
      dbPath: string
      setupCodePath: string // the server writes its setup code here until GitHub is connected
      logPath: string
      probe?: (url: string) => Promise<Probe>
      timing?: Partial<ServerTiming>
    },
  ) {
    super()
    this.timing = { ...TIMING, ...opts.timing }
  }

  status(): ServerStatus {
    return { state: this.state, url: this.opts.url, ...(this.error ? { error: this.error } : {}) }
  }

  // start uses the jove server already on the port, or starts one. It
  // resolves once the server answers, or once starting it has failed.
  async start(): Promise<void> {
    if (this.state === "starting" || this.state === "running" || this.state === "attached") return this.settled()
    this.quitting = false
    this.failures = []
    this.error = undefined
    const gen = ++this.generation
    this.set("starting")
    const found = await this.probe()
    if (gen !== this.generation) return
    if (found === "jove") return this.set("attached")
    if (found === "other") return this.fail(`Port ${new URL(this.opts.url).port} is in use by another program, so jove can't start its server there`)
    this.spawn(gen)
    return this.settled()
  }

  // ready resolves once the server answers, waiting while it starts or
  // starts again, and rejects if it can't be started.
  ready(): Promise<void> {
    return new Promise((resolve, reject) => {
      const check = () => {
        if (this.state === "running" || this.state === "attached") {
          this.off("changed", check)
          resolve()
        } else if (this.state === "failed") {
          this.off("changed", check)
          reject(new Error(this.error ?? "the jove server couldn't start"))
        }
      }
      this.on("changed", check)
      check()
    })
  }

  // stop shuts down the server the app started, handing it Ctrl-C so it
  // finishes what it's doing. A server the app found running is left alone.
  async stop(): Promise<void> {
    this.quitting = true
    this.generation++
    clearTimeout(this.respawnTimer)
    const proc = this.proc
    if (!proc || proc.exitCode !== null) {
      if (this.state !== "attached") this.set("stopped")
      return
    }
    await new Promise<void>((resolve) => {
      const kill = setTimeout(() => proc.kill("SIGKILL"), this.timing.stopGraceMs)
      proc.once("exit", () => {
        clearTimeout(kill)
        resolve()
      })
      proc.kill("SIGINT")
    })
  }

  // restart stops the server, if the app started it, and starts again,
  // forgetting earlier failures.
  async restart(): Promise<void> {
    await this.stop()
    this.state = "stopped"
    return this.start()
  }

  // setupCode is the one-time code a server the app started is waiting
  // for, until GitHub is connected. A server found running keeps its own.
  setupCode(): string | undefined {
    if (this.state !== "running") return undefined
    try {
      return fs.readFileSync(this.opts.setupCodePath, "utf8").trim() || undefined
    } catch {
      return undefined
    }
  }

  get logPath(): string {
    return this.opts.logPath
  }

  // settled resolves once the server answers or has failed.
  private settled(): Promise<void> {
    return this.ready().catch(() => {})
  }

  private probe(): Promise<Probe> {
    return (this.opts.probe ?? probeHealth)(this.opts.url)
  }

  private spawn(gen: number) {
    const port = new URL(this.opts.url).port || "80"
    const args = ["server", "--addr", `127.0.0.1:${port}`, "--db", this.opts.dbPath, "--setup-code-file", this.opts.setupCodePath]
    fs.mkdirSync(path.dirname(this.opts.logPath), { recursive: true })
    fs.mkdirSync(path.dirname(this.opts.dbPath), { recursive: true })
    const log = fs.createWriteStream(this.opts.logPath, { flags: "a" })
    log.write(`\n--- ${new Date().toISOString()} jove ${args.join(" ")}\n`)
    const proc = this.opts.jove.spawn(args)
    this.proc = proc
    this.tail = []
    const onData = (chunk: Buffer) => {
      log.write(chunk)
      this.tail.push(...chunk.toString().split("\n").filter((l) => l.trim()))
      this.tail.splice(0, Math.max(0, this.tail.length - TAIL_LINES))
    }
    proc.stdout?.on("data", onData)
    proc.stderr?.on("data", onData)
    proc.on("error", (err) => {
      log.end()
      if (this.proc === proc) this.proc = undefined
      this.fail(`couldn't start jove: ${err.message}`)
    })
    proc.on("exit", (code, signal) => {
      log.end()
      this.exited(proc, code, signal)
    })
    void this.waitUntilUp(gen, proc)
  }

  private async waitUntilUp(gen: number, proc: ChildProcess) {
    const deadline = Date.now() + this.timing.startTimeoutMs
    while (gen === this.generation && this.proc === proc && proc.exitCode === null) {
      if ((await this.probe()) === "jove") {
        if (gen === this.generation && this.proc === proc) this.set("running")
        return
      }
      if (Date.now() > deadline) {
        this.fail(`the jove server didn't answer within ${Math.round(this.timing.startTimeoutMs / 1000)}s`)
        proc.kill("SIGKILL")
        return
      }
      await sleep(this.timing.pollMs)
    }
  }

  private exited(proc: ChildProcess, code: number | null, signal: NodeJS.Signals | null) {
    if (this.proc !== proc) return
    this.proc = undefined
    if (this.quitting) return this.set("stopped")
    if (this.state === "failed") return
    const why = lastLine(this.tail.join("\n")) || `jove server exited (${code ?? signal})`
    const now = Date.now()
    this.failures = [...this.failures.filter((t) => now - t < this.timing.failureWindowMs), now]
    if (this.failures.length >= this.timing.maxFailures) return this.fail(why)
    // It stopped on its own: start it again after a wait that grows with
    // each stop, saying why meanwhile.
    const wait = this.timing.backoffMs[Math.min(this.failures.length - 1, this.timing.backoffMs.length - 1)] ?? 1000
    this.error = why
    this.set("starting")
    const gen = ++this.generation
    this.respawnTimer = setTimeout(() => {
      if (gen === this.generation && !this.quitting) this.spawn(gen)
    }, wait)
  }

  private fail(error: string) {
    this.error = error
    this.set("failed")
  }

  private set(state: ServerState) {
    if (state === "running" || state === "attached") this.error = undefined
    this.state = state
    this.emit("changed", this.status())
  }
}

// probeHealth asks the port what's there: jove answers /v1/health with its
// status and version.
export async function probeHealth(url: string): Promise<Probe> {
  let res: Response
  try {
    res = await fetch(new URL("/v1/health", url), { signal: AbortSignal.timeout(2000) })
  } catch {
    return "none"
  }
  try {
    const body = (await res.json()) as { status?: unknown; version?: unknown }
    return res.ok && body.status === "ok" && typeof body.version === "string" ? "jove" : "other"
  } catch {
    return "other"
  }
}

function sleep(ms: number): Promise<void> {
  return new Promise((r) => setTimeout(r, ms))
}
