import { EventEmitter } from "node:events"
import fs from "node:fs"
import os from "node:os"
import path from "node:path"
import { describe, expect, it } from "vitest"
import { lastLine, type Jove } from "./jove"
import { runnerName, validProject } from "./naming"
import { allowedInWindow, normalizeServer, openableExternally } from "./navigation"
import { RunnerManager } from "./runners"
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
})

describe("validProject", () => {
  it.each(["alice/recipe-app", "weekend-hackers/site.v2", "a/b"])("accepts %s", (p) => expect(validProject(p)).toBe(true))
  it.each(["alice", "alice/", "/app", "Alice/app", "alice/app/x", "alice/app --trust-tasks", "-x/app", 42])("rejects %s", (p) =>
    expect(validProject(p)).toBe(false),
  )
})

describe("navigation", () => {
  const server = "https://jove.run"
  it("keeps the server and GitHub sign-in in the window", () => {
    expect(allowedInWindow("https://jove.run/alice/app", server)).toBe(true)
    expect(allowedInWindow("https://github.com/login/oauth/authorize?x=1", server)).toBe(true)
  })
  it("sends everything else to the browser", () => {
    expect(allowedInWindow("https://jove.run.evil.example/", server)).toBe(false)
    expect(allowedInWindow("http://github.com/login", server)).toBe(false)
    expect(allowedInWindow("https://example.com/", server)).toBe(false)
    expect(allowedInWindow("not a url", server)).toBe(false)
  })
  it("only hands web pages to the browser", () => {
    expect(openableExternally("https://github.com/alice/app/pull/3")).toBe(true)
    expect(openableExternally("file:///etc/passwd")).toBe(false)
    expect(openableExternally("vscode://open")).toBe(false)
  })
  it("normalizes server addresses to their origin", () => {
    expect(normalizeServer("https://jove.run/")).toBe("https://jove.run")
    expect(normalizeServer("http://localhost:7070/x")).toBe("http://localhost:7070")
    expect(() => normalizeServer("file:///x")).toThrow()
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

function manager(opts: { signedIn: boolean; saved?: StartOptions[] }) {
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
    expect(saved()).toEqual([recipe])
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
    await m.start(recipe)
    await m.stop(recipe.project)
    expect(fake.procs[0]?.signals).toEqual(["SIGINT"])
    expect(m.list()).toEqual([])
    expect(saved()).toEqual([])
  })

  it("keeps runners remembered when the app quits", async () => {
    const { m, saved } = manager({ signedIn: true })
    await m.start(recipe)
    await m.stopAll()
    expect(saved()).toEqual([recipe])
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
    const { m, fake } = manager({ signedIn: true, saved: [recipe, { project: "bad project", agent: "claude", trustTasks: false }] })
    m.restore()
    await new Promise((r) => setTimeout(r, 0))
    expect(fake.procs.map((p) => p.args[3])).toEqual(["alice/recipe-app"])
  })

  it("refuses projects and agents it doesn't know", async () => {
    const { m } = manager({ signedIn: true })
    await expect(m.start({ ...recipe, project: "alice/app --unsafe-no-sandbox" })).rejects.toThrow()
    await expect(m.start({ ...recipe, agent: "rm" as never })).rejects.toThrow()
  })
})
