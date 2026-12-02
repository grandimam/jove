import { describe, expect, it } from "vitest"
import { desktopError, getDesktop, localRunnerStatus, type LocalRunner } from "./desktop"

const runner: LocalRunner = { name: "laptop-alice-app", project: "alice/app", agent: "claude", trustTasks: false, state: "running" }

describe("desktop", () => {
  it("isn't there in a browser", () => {
    expect(getDesktop()).toBeUndefined()
  })

  it("shows the app's own error message", () => {
    expect(desktopError(new Error("Error invoking remote method 'jove:runners:start': Error: unknown agent \"x\""))).toBe('unknown agent "x"')
    expect(desktopError(new Error("plain"))).toBe("plain")
  })

  it("says what a runner on this computer is doing", () => {
    expect(localRunnerStatus(runner)).toBe("Waiting for tasks")
    expect(localRunnerStatus({ ...runner, current: "alice/app#12" })).toBe("Working on alice/app#12")
    expect(localRunnerStatus({ ...runner, state: "failed", error: "claude isn't installed" })).toBe("Stopped: claude isn't installed")
  })
})
