import type { Priority, Task, TaskStatus } from "./types"

export interface Column {
  status: TaskStatus
  title: string
  tasks: Task[]
}

export const STATUS_TITLES: Record<TaskStatus, string> = {
  queued: "Queued",
  running: "Running",
  review: "In review",
  done: "Done",
  failed: "Failed",
  canceled: "Canceled",
}

const BOARD: TaskStatus[] = ["queued", "running", "review", "done"]
const PRIORITY_RANK: Record<Priority, number> = { high: 0, normal: 1, low: 2 }

// sortTasks orders tasks with one status the way people expect to read them:
// the queue in the order runners take it, done newest first, everything else
// by number.
export function sortTasks(status: TaskStatus, tasks: Task[]): Task[] {
  if (status === "queued") return queueOrder(tasks)
  const sorted = [...tasks]
  if (status === "done" || status === "canceled") {
    sorted.sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at))
  } else {
    sorted.sort((a, b) => a.number - b.number)
  }
  return sorted
}

// queueOrder is the order runners take queued tasks: high priority first, and
// within a priority, requesters take turns, each one's oldest task first. The
// server also remembers whose turn came last, so it can differ slightly.
function queueOrder(tasks: Task[]): Task[] {
  const out: Task[] = []
  for (const priority of Object.keys(PRIORITY_RANK) as Priority[]) {
    const byRequester = new Map<string, Task[]>() // in order of each one's oldest task
    for (const t of tasks.filter((t) => t.priority === priority).sort((a, b) => a.number - b.number)) {
      byRequester.set(t.created_by, [...(byRequester.get(t.created_by) ?? []), t])
    }
    const queues = [...byRequester.values()]
    for (let turn = 0; queues.some((q) => turn < q.length); turn++) {
      for (const q of queues) if (turn < q.length) out.push(q[turn])
    }
  }
  return out
}

export function byStatus(tasks: Task[]): Record<TaskStatus, Task[]> {
  const out = { queued: [], running: [], review: [], done: [], failed: [], canceled: [] } as Record<TaskStatus, Task[]>
  for (const t of tasks) out[t.status]?.push(t)
  for (const s of Object.keys(out) as TaskStatus[]) out[s] = sortTasks(s, out[s])
  return out
}

// groupTasks lays tasks out as board columns. A Failed column appears only
// when something failed, since those need a person.
export function groupTasks(tasks: Task[]): { columns: Column[]; canceled: number } {
  const by = byStatus(tasks)
  const columns: Column[] = BOARD.map((status) => ({ status, title: STATUS_TITLES[status], tasks: by[status] }))
  if (by.failed.length > 0) columns.push({ status: "failed", title: STATUS_TITLES.failed, tasks: by.failed })
  return { columns, canceled: by.canceled.length }
}

export function parseTags(input: string): string[] {
  const tags: string[] = []
  for (const raw of input.split(/[,\s]+/)) {
    const tag = raw.trim().toLowerCase()
    if (tag && !tags.includes(tag)) tags.push(tag)
  }
  return tags
}
