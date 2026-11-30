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
// the queue in the order runners take it (high priority, then oldest), done
// newest first, everything else by number.
export function sortTasks(status: TaskStatus, tasks: Task[]): Task[] {
  const sorted = [...tasks]
  if (status === "queued") {
    sorted.sort((a, b) => PRIORITY_RANK[a.priority] - PRIORITY_RANK[b.priority] || a.number - b.number)
  } else if (status === "done" || status === "canceled") {
    sorted.sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at))
  } else {
    sorted.sort((a, b) => a.number - b.number)
  }
  return sorted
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
