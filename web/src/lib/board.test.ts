import { describe, expect, it } from "vitest"
import { groupTasks, parseTags } from "./board"
import { ago, duration } from "./time"
import type { Task } from "./types"

const task = (n: number, status: Task["status"], extra: Partial<Task> = {}): Task => ({
  project: "g/p", number: n, title: `t${n}`, tags: [], priority: "normal", status,
  created_by: "dev", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", attempts: 0, ...extra,
})

describe("groupTasks", () => {
  it("orders the queue the way runners take it", () => {
    const { columns } = groupTasks([
      task(1, "queued", { priority: "low" }), task(2, "queued"), task(3, "queued", { priority: "high" }), task(4, "queued"),
    ])
    expect(columns[0].tasks.map((t) => t.number)).toEqual([3, 2, 4, 1])
  })

  it("lets requesters take turns within a priority", () => {
    const by = (n: number, who: string, priority: Task["priority"] = "normal") => task(n, "queued", { created_by: who, priority })
    const { columns } = groupTasks([by(1, "aisha"), by(2, "aisha"), by(3, "aisha"), by(4, "ben"), by(5, "chen"), by(6, "ben", "high")])
    expect(columns[0].tasks.map((t) => t.number)).toEqual([6, 1, 4, 5, 2, 3])
  })

  it("shows newest done first and adds Failed only when needed", () => {
    const { columns, canceled } = groupTasks([
      task(1, "done", { updated_at: "2026-12-01T01:00:00Z" }), task(2, "done", { updated_at: "2026-12-01T02:00:00Z" }),
      task(3, "canceled"),
    ])
    expect(columns.map((c) => c.status)).toEqual(["queued", "running", "review", "done"])
    expect(columns[3].tasks.map((t) => t.number)).toEqual([2, 1])
    expect(canceled).toBe(1)
    expect(groupTasks([task(5, "failed")]).columns.at(-1)?.status).toBe("failed")
  })
})

describe("parseTags", () => {
  it("splits, lowercases and dedupes", () => {
    expect(parseTags("Backend, hard  backend,,tests")).toEqual(["backend", "hard", "tests"])
  })
})

describe("time", () => {
  const now = Date.parse("2026-12-01T12:00:00Z")
  it("formats relative times", () => {
    expect(ago("2026-12-01T11:59:30Z", now)).toBe("just now")
    expect(ago("2026-12-01T11:55:00Z", now)).toBe("5m ago")
    expect(ago("2026-12-01T09:00:00Z", now)).toBe("3h ago")
  })
  it("formats durations", () => {
    expect(duration("2026-12-01T12:00:00Z", "2026-12-01T12:00:42Z")).toBe("42s")
    expect(duration("2026-12-01T12:00:00Z", "2026-12-01T12:03:05Z")).toBe("3m 5s")
  })
})
