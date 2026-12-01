import { describe, expect, it } from "vitest"
import { capsLabel, restingFor, runnerState, sandboxLabel } from "./runners"
import type { Runner } from "./types"

const runner = (extra: Partial<Runner> = {}): Runner => ({
  name: "aisha/macbook", agent: "fake", online: true, created_at: "2026-12-01T00:00:00Z", tags: [], include_untagged: true, ...extra,
})

// Local times, so the labels don't depend on the machine's time zone.
const now = new Date(2026, 11, 1, 9, 30).getTime()
const at = (day: number, hour: number) => new Date(2026, 11, day, hour, 0).toISOString()

describe("runnerState", () => {
  it("rests while a daily cap holds, and only then", () => {
    expect(runnerState(runner({ capped_until: at(1, 14) }), now)).toBe("resting")
    expect(runnerState(runner({ capped_until: at(1, 9) }), now)).toBe("idle") // the cap has lifted
    expect(runnerState(runner({ capped_until: at(1, 14), current: "g/p#3" }), now)).toBe("busy")
    expect(runnerState(runner({ capped_until: at(1, 14), online: false }), now)).toBe("offline")
  })
})

describe("restingFor", () => {
  it("says until when and why", () => {
    expect(restingFor(runner({ capped_until: at(1, 14), capped_by: "tasks" }), now)).toBe("until 14:00 (daily cap reached)")
    expect(restingFor(runner({ capped_until: at(2, 8), capped_by: "agent_time" }), now)).toBe(
      "until tomorrow 08:00 (daily agent time reached)",
    )
    expect(restingFor(runner(), now)).toBeUndefined()
  })
})

describe("capsLabel", () => {
  it("lists the caps the owner set", () => {
    expect(capsLabel(runner({ max_tasks_per_day: 10, max_agent_minutes_per_day: 180 }))).toBe("10 tasks · 3h agent time a day")
    expect(capsLabel(runner({ max_tasks_per_day: 1 }))).toBe("1 task a day")
    expect(capsLabel(runner())).toBeUndefined()
  })
})

describe("sandboxLabel", () => {
  it("names the sandbox, or says there's none", () => {
    expect(sandboxLabel(runner({ sandbox: "seatbelt" }))).toBe("seatbelt")
    expect(sandboxLabel(runner({ sandbox: "bubblewrap" }))).toBe("bubblewrap")
    expect(sandboxLabel(runner({ sandbox: "none" }))).toBe("no sandbox")
    expect(sandboxLabel(runner({ sandbox: "none", unsafe_no_sandbox: true }))).toBe("no sandbox · unsafe")
    expect(sandboxLabel(runner())).toBeUndefined()
  })
})
