import { formatMS } from "./time"
import type { Runner } from "./types"

export type RunnerState = "offline" | "busy" | "resting" | "idle"

// runnerState is what a runner is doing now. A runner resting at a daily cap
// is online but takes no tasks until the cap lifts.
export function runnerState(r: Runner, now = Date.now()): RunnerState {
  if (!r.online) return "offline"
  if (r.current) return "busy"
  if (resting(r, now)) return "resting"
  return "idle"
}

function resting(r: Runner, now: number): boolean {
  return !!r.capped_until && Date.parse(r.capped_until) > now
}

// restingFor explains a resting runner: "until 14:00 (daily cap reached)".
// Caps look back 24 hours, so the time is today or tomorrow.
export function restingFor(r: Runner, now = Date.now()): string | undefined {
  if (!r.capped_until || !resting(r, now)) return undefined
  const until = new Date(r.capped_until)
  const time = `${String(until.getHours()).padStart(2, "0")}:${String(until.getMinutes()).padStart(2, "0")}`
  const day = until.toDateString() === new Date(now).toDateString() ? "" : "tomorrow "
  const why = r.capped_by === "agent_time" ? "daily agent time reached" : "daily cap reached"
  return `until ${day}${time} (${why})`
}

// capsLabel lists a runner's daily caps, which only its owner sees:
// "10 tasks · 3h agent time a day".
export function capsLabel(r: Runner): string | undefined {
  const caps: string[] = []
  if (r.max_tasks_per_day) caps.push(`${r.max_tasks_per_day} ${r.max_tasks_per_day === 1 ? "task" : "tasks"}`)
  if (r.max_agent_minutes_per_day) caps.push(`${formatMS(r.max_agent_minutes_per_day * 60_000)} agent time`)
  return caps.length ? `${caps.join(" · ")} a day` : undefined
}

// sandboxLabel says how a runner confines its agent: "seatbelt",
// "bubblewrap", "no sandbox", or "no sandbox · unsafe" for one started with
// --unsafe-no-sandbox. Undefined when the server doesn't say.
export function sandboxLabel(r: Runner): string | undefined {
  if (!r.sandbox) return undefined
  if (r.sandbox !== "none") return r.sandbox
  return r.unsafe_no_sandbox ? "no sandbox · unsafe" : "no sandbox"
}
