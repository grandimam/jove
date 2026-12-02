import { EventEmitter } from "node:events"
import fs from "node:fs"
import os from "node:os"
import path from "node:path"
import { describe, expect, it } from "vitest"
import { lastLine, type Jove } from "./jove"
import { runnerName, validProject, validRunnerName } from "./naming"
import { allowedInWindow, openableExternally } from "./navigation"
import { RunnerManager } from "./runners"
import { LocalServer, type Probe, type ServerStatus } from "./server"
import { parseEnv } from "./shellenv"
import { IPC, type LocalRunner, type StartOptions } from "./types"

describe("runnerName", () => {
  it("is a valid handle made of the host and project", () => {
    expect(runnerName("Aishas-MacBook.local", "alice/recipe-app")).toBe("aishas-macbook-alice-recipe-app")
  })
  it("shortens long names with a hash, keeping them distinct", () => {
    const a = runnerName("a-very-long-hostname-indeed", "weekend-hackers/recipe-app")
    const b = runnerName("a-very-long-hostname-indeed", "weekend-hackers/recipe-api")
    expect(a.length).toBeLessThanOrEqual(39)
    expect(a).toMatch(/^[a-z0-9](?:[a-z0-9]|-[a-z0-9])*$/)
    expect(a).not.toBe(b)
  })
  it("numbers a project's later runners, keeping the first runner's name", () => {
    expect(runnerName("laptop", "alice/recipe-app", 1)).toBe("laptop-alice-recipe-app")
    expect(runnerName("laptop", "alice/recipe-app", 2)).toBe("laptop-alice-recipe-app-2")
  })
  it("keeps the number when it shortens a long name", () => {
    const names = [1, 2, 3, 12].map((n) => runnerName("a-very-long-hostname-indeed", "weekend-hackers/recipe-app", n))
    for (const n of names) {
      expect(n.length).toBeLessThanOrEqual(39)
      expect(validRunnerName(n)).toBe(true)
    }
    expect(new Set(names).size).toBe(4)
    expect(names[3]).toMatch(/-12$/)
  })
})

describe("validProject", () => {
  it.each(["alice/recipe-app", "weekend-hackers/site.v2", "a/b"])("accepts %s", (p) => expect(validProject(p)).toBe(true))
  it.each(["alice", "alice/", "/app", "Alice/app", "alice/app/x", "alice/app --trust-tasks", "-x/app", 42])("rejects %s", (p) =>
    expect(validProject(p)).toBe(false),
  )
})

describe("navigation", () => {
  const server = "http://localhost:7070"
  it("keeps the server and GitHub sign-in in the window", () => {
    expect(allowedInWindow("http://localhost:7070/alice/app", server)).toBe(true)
    expect(allowedInWindow("https://github.com/login/oauth/authorize?x=1", server)).toBe(true)
  })
  it("sends everything else to the browser", () => {
    expect(allowedInWindow("http://localhost:7071/", server)).toBe(false)
    expect(allowedInWindow("http://localhost.evil.example:7070/", server)).toBe(false)
    expect(allowedInWindow("http://github.com/login", server)).toBe(false)
    expect(allowedInWindow("https://example.com/", server)).toBe(false)
    expect(allowedInWindow("not a url", server)).toBe(false)
  })
  it("only hands web pages to the browser", () => {
    expect(openableExternally("https://github.com/alice/app/pull/3")).toBe(true)
    expect(openableExternally("file:///etc/passwd")).toBe(false)
    expect(openableExternally("vscode://open")).toBe(false)
  })
})

describe("parseEnv", () => {
  it("reads the environment between the markers, ignoring shell noise", () => {
    const out = "Welcome!\n__JOVE_ENV__PATH=/opt/homebrew/bin:/usr/bin\0CLAUDE_CODE_OAUTH_TOKEN=a=b\0__JOVE_ENV__more noise"
    expect(parseEnv(out)).toEqual({ PATH: "/opt/homebrew/bin:/usr/bin", CLAUDE_CODE_OAUTH_TOKEN: "a=b" })
  })
  it("gives up without both markers", () => {
    expect(parseEnv("PATH=/usr/bin")).toBeUndefined()
  })
})

describe("lastLine", () => {
  it("is jove's own reason, without its prefix", () => {
    expect(lastLine("✓ runner up\njove: runner was replaced by another with the same name\n\n")).toBe(
      "runner was replaced by another with the same name",
    )
  })
})

it("the preload uses the same channel names as the main process", () => {
  const preload = fs.readFileSync(path.join(__dirname, "preload.ts"), "utf8")
  for (const channel of Object.values(IPC)) expect(preload).toContain(`"${channel}"`)
})

// A fake jove: `runner start` processes that run until signalled, and
// answers for whoami and runner list.
class FakeProc extends EventEmitter {
  stdout = new EventEmitter()
  stderr = new EventEmitter()
  exitCode: number | null = null
  signals: string[] = []
  constructor(readonly args: string[]) {
    super()
  }
  kill(signal: string) {
    this.signals.push(signal)
    this.exit(signal === "SIGINT" ? 0 : 1)
    return true
  }
  exit(code: number) {
    if (this.exitCode !== null) return
    this.exitCode = code
    this.emit("exit", code, null)
  }
}

function fakeJove(opts: { signedIn: boolean }) {
  const procs: FakeProc[] = []
  const remote: { name: string; online: boolean; current?: string }[] = []
  const jove = {
    json: async (args: string[]) => {
      if (args[0] === "whoami") {
        if (!opts.signedIn) throw new Error("sign in required")
        return { handle: "alice" }
      }
      if (args.join(" ") === "runner list") return remote
      throw new Error(`unexpected ${args.join(" ")}`)
    },
    spawn: (args: string[]) => {
      const p = new FakeProc(args)
      procs.push(p)
      return p
    },
  } as unknown as Jove
  return { jove, procs, remote }
}

function manager(opts: { signedIn: boolean; saved?: StartOptions[]; ready?: () => Promise<void> }) {
  const fake = fakeJove(opts)
  let saved = opts.saved ?? []
  let signIns = 0
  const logDir = fs.mkdtempSync(path.join(os.tmpdir(), "jove-desktop-test-"))
  const m = new RunnerManager({
    jove: fake.jove,
    host: "laptop",
    logDir,
    store: { load: () => saved, save: (r) => (saved = r) },
    signIn: async () => {
      signIns++
      opts.signedIn = true
    },
    ready: opts.ready,
  })
  const states: LocalRunner[][] = []
  m.on("changed", (l: LocalRunner[]) => states.push(l))
  return { m, fake, saved: () => saved, signIns: () => signIns, states }
}

const recipe: StartOptions = { project: "alice/recipe-app", agent: "claude", trustTasks: false }

describe("RunnerManager", () => {
  it("starts jove runner start with a name of its own, and remembers it", async () => {
    const { m, fake, saved } = manager({ signedIn: true })
    await m.start(recipe)
    expect(fake.procs[0]?.args).toEqual(["runner", "start", "-p", "alice/recipe-app", "--agent", "claude", "--name", "laptop-alice-recipe-app"])
    expect(saved()).toEqual([{ ...recipe, name: "laptop-alice-recipe-app" }])
    expect(m.list()[0]?.state).toBe("starting")
  })

  it("passes --trust-tasks only when asked", async () => {
    const { m, fake } = manager({ signedIn: true })
    await m.start({ ...recipe, trustTasks: true })
    expect(fake.procs[0]?.args).toContain("--trust-tasks")
  })

  it("signs in first when this computer isn't signed in, once for several runners", async () => {
    const { m, fake, signIns } = manager({ signedIn: false })
    await Promise.all([m.start(recipe), m.start({ ...recipe, project: "alice/other" })])
    expect(signIns()).toBe(1)
    expect(fake.procs).toHaveLength(2)
  })

  it("shows what the server says the runner is doing", async () => {
    const { m, fake } = manager({ signedIn: true })
    await m.start(recipe)
    fake.remote.push({ name: "alice/laptop-alice-recipe-app", online: true, current: "alice/recipe-app#12" })
    m.applyServerState(fake.remote)
    expect(m.list()[0]).toMatchObject({ state: "running", current: "alice/recipe-app#12" })
  })

  it("stops with Ctrl-C, so the task goes back to the queue, and forgets it", async () => {
    const { m, fake, saved } = manager({ signedIn: true })
    const r = await m.start(recipe)
    await m.stop(r.name)
    expect(fake.procs[0]?.signals).toEqual(["SIGINT"])
    expect(m.list()).toEqual([])
    expect(saved()).toEqual([])
  })

  it("keeps runners remembered when the app quits", async () => {
    const { m, saved } = manager({ signedIn: true })
    await m.start(recipe)
    await m.stopAll()
    expect(saved()).toEqual([{ ...recipe, name: "laptop-alice-recipe-app" }])
  })

  it("says why a runner stopped on its own, without starting it again", async () => {
    const { m, fake } = manager({ signedIn: true })
    await m.start(recipe)
    fake.procs[0]?.stderr.emit("data", Buffer.from("jove: claude isn't installed\n"))
    fake.procs[0]?.exit(1)
    expect(m.list()[0]).toMatchObject({ state: "failed", error: "claude isn't installed" })
    expect(fake.procs).toHaveLength(1)
  })

  it("restarts the runners remembered from last time", async () => {
    const { m, fake } = manager({
      signedIn: true,
      saved: [
        { ...recipe, name: "laptop-alice-recipe-app" },
        { ...recipe, agent: "codex", name: "laptop-alice-recipe-app-2" },
        { project: "bad project", agent: "claude", trustTasks: false },
      ],
    })
    m.restore()
    await new Promise((r) => setTimeout(r, 0))
    expect(fake.procs.map((p) => [p.args[3], p.args[5], p.args[7]])).toEqual([
      ["alice/recipe-app", "claude", "laptop-alice-recipe-app"],
      ["alice/recipe-app", "codex", "laptop-alice-recipe-app-2"],
    ])
  })

  it("names runners remembered by older versions, which had one per project", async () => {
    const { m, fake, saved } = manager({ signedIn: true, saved: [recipe] })
    m.restore()
    await new Promise((r) => setTimeout(r, 0))
    expect(fake.procs[0]?.args).toContain("laptop-alice-recipe-app")
    expect(saved()).toEqual([{ ...recipe, name: "laptop-alice-recipe-app" }])
  })

  it("runs several runners for one project, each with its own name", async () => {
    const { m, fake, saved } = manager({ signedIn: true })
    const first = await m.start(recipe)
    const second = await m.start({ ...recipe, agent: "codex" })
    const third = await m.start(recipe)
    expect([first.name, second.name, third.name]).toEqual(["laptop-alice-recipe-app", "laptop-alice-recipe-app-2", "laptop-alice-recipe-app-3"])
    expect(fake.procs).toHaveLength(3)
    expect(saved().map((r) => r.name)).toEqual([first.name, second.name, third.name])

    // Stopping one leaves the others; the next one added takes its name.
    await m.stop(second.name)
    expect(fake.procs[1]?.signals).toEqual(["SIGINT"])
    expect(fake.procs[0]?.signals).toEqual([])
    expect(m.list().map((r) => r.name)).toEqual([first.name, third.name])
    expect((await m.start(recipe)).name).toBe(second.name)
  })

  it("starts a failed runner again by its name, without adding another", async () => {
    const { m, fake } = manager({ signedIn: true })
    const r = await m.start(recipe)
    fake.procs[0]?.exit(1)
    expect(m.list()[0]?.state).toBe("failed")
    await m.start({ ...recipe, name: r.name })
    expect(m.list().map((x) => [x.name, x.state])).toEqual([[r.name, "starting"]])
    expect(fake.procs).toHaveLength(2)
    // A running one, asked again by name, keeps going as it is.
    await m.start({ ...recipe, name: r.name })
    expect(fake.procs).toHaveLength(2)
    await expect(m.start({ ...recipe, project: "alice/other", name: r.name })).rejects.toThrow()
  })

  it("waits for the local server, and says why when it couldn't start", async () => {
    let fail: (err: Error) => void = () => {}
    const { m, fake } = manager({ signedIn: true, ready: () => new Promise((_, reject) => (fail = reject)) })
    const started = m.start(recipe)
    await new Promise((r) => setTimeout(r, 0))
    expect(fake.procs).toHaveLength(0)
    fail(new Error("Port 7070 is in use by another program"))
    await started
    expect(m.list()[0]).toMatchObject({ state: "failed", error: "Port 7070 is in use by another program" })
  })

  it("refuses projects and agents it doesn't know", async () => {
    const { m } = manager({ signedIn: true })
    await expect(m.start({ ...recipe, project: "alice/app --unsafe-no-sandbox" })).rejects.toThrow()
    await expect(m.start({ ...recipe, agent: "rm" as never })).rejects.toThrow()
    await expect(m.start({ ...recipe, name: "../../etc/passwd" })).rejects.toThrow()
  })
})

// A fake jove server: `jove server` processes that answer health checks
// while they run, unless something else already answers on the port.
function localServer(opts: { answering?: Probe } = {}) {
  const procs: FakeProc[] = []
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "jove-desktop-server-"))
  const jove = {
    spawn: (args: string[]) => {
      const p = new FakeProc(args)
      procs.push(p)
      return p
    },
  } as unknown as Jove
  const setupCodePath = path.join(dir, "setup-code")
  const s = new LocalServer({
    jove,
    url: "http://localhost:7070",
    dbPath: path.join(dir, "jove.db"),
    setupCodePath,
    logPath: path.join(dir, "logs", "server.log"),
    probe: async () => opts.answering ?? (procs.some((p) => p.exitCode === null) ? "jove" : "none"),
    timing: { pollMs: 1, startTimeoutMs: 1000, backoffMs: [5, 10], maxFailures: 3, failureWindowMs: 60_000, stopGraceMs: 100 },
  })
  const states: ServerStatus[] = []
  s.on("changed", (st: ServerStatus) => states.push(st))
  return { s, procs, dir, setupCodePath, states }
}

async function until(cond: () => boolean, ms = 2000) {
  const deadline = Date.now() + ms
  while (!cond()) {
    if (Date.now() > deadline) throw new Error("timed out")
    await new Promise((r) => setTimeout(r, 2))
  }
}

describe("LocalServer", () => {
  it("starts jove server on this computer and waits until it answers", async () => {
    const { s, procs, dir } = localServer()
    await s.start()
    expect(s.status().state).toBe("running")
    expect(procs[0]?.args).toEqual([
      "server",
      "--addr",
      "127.0.0.1:7070",
      "--db",
      path.join(dir, "jove.db"),
      "--setup-code-file",
      path.join(dir, "setup-code"),
    ])
    await expect(s.ready()).resolves.toBeUndefined()
  })

  it("stops the server it started with Ctrl-C", async () => {
    const { s, procs } = localServer()
    await s.start()
    await s.stop()
    expect(procs[0]?.signals).toEqual(["SIGINT"])
    expect(s.status().state).toBe("stopped")
  })

  it("uses a jove server that's already running, and leaves it running", async () => {
    const { s, procs } = localServer({ answering: "jove" })
    await s.start()
    expect(s.status().state).toBe("attached")
    expect(procs).toHaveLength(0)
    await s.stop()
    expect(s.status().state).toBe("attached")
  })

  it("won't start where another program has the port", async () => {
    const { s, procs } = localServer({ answering: "other" })
    await s.start()
    expect(s.status()).toMatchObject({ state: "failed", error: expect.stringContaining("Port 7070 is in use") })
    expect(procs).toHaveLength(0)
    await expect(s.ready()).rejects.toThrow("Port 7070 is in use")
  })

  it("starts it again when it stops on its own, then gives up saying why", async () => {
    const { s, procs, states } = localServer()
    await s.start()
    procs[0]?.stderr.emit("data", Buffer.from("level=ERROR msg=\"database is locked\"\n"))
    procs[0]?.exit(1)
    expect(s.status()).toMatchObject({ state: "starting", error: 'level=ERROR msg="database is locked"' })
    await until(() => s.status().state === "running")
    expect(procs).toHaveLength(2)

    procs[1]?.exit(1)
    await until(() => procs.length === 3 && s.status().state === "running")
    procs[2]?.stderr.emit("data", Buffer.from("jove: listen tcp 127.0.0.1:7070: bind: address already in use\n"))
    procs[2]?.exit(1)
    expect(s.status()).toMatchObject({ state: "failed", error: "listen tcp 127.0.0.1:7070: bind: address already in use" })
    expect(states.map((st) => st.state)).toContain("starting")
    await new Promise((r) => setTimeout(r, 30))
    expect(procs).toHaveLength(3)

    // Restarting from the menu bar forgets the earlier failures.
    await s.restart()
    expect(s.status().state).toBe("running")
    expect(procs).toHaveLength(4)
  })

  it("hands over the setup code only from a server it started", async () => {
    const started = localServer()
    fs.writeFileSync(started.setupCodePath, "ABCD-EFGH-JKLM\n")
    expect(started.s.setupCode()).toBeUndefined() // not running yet
    await started.s.start()
    expect(started.s.setupCode()).toBe("ABCD-EFGH-JKLM")
    fs.rmSync(started.setupCodePath)
    expect(started.s.setupCode()).toBeUndefined()

    const found = localServer({ answering: "jove" })
    fs.writeFileSync(found.setupCodePath, "ABCD-EFGH-JKLM\n")
    await found.s.start()
    expect(found.s.setupCode()).toBeUndefined()
  })
})
