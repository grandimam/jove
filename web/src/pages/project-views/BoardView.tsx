import { ListTodo, Plus } from "lucide-react"
import { useMemo } from "react"
import { StatusIcon } from "@/components/icons"
import { SITE_COLUMN, usePublicMode } from "@/components/mode"
import { EmptyState, ErrorState } from "@/components/states"
import { TaskCard } from "@/components/TaskCard"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { groupTasks } from "@/lib/board"
import { cn } from "@/lib/utils"
import { useProject } from "@/pages/project"

const MAX_DONE = 40

export function BoardView() {
  const publicMode = usePublicMode()
  const { tasks, newTask, canAdd } = useProject()
  const board = useMemo(() => groupTasks(tasks.data ?? []), [tasks.data])

  if (tasks.isPending) {
    return (
      <div className="grid gap-3 p-3 md:auto-cols-[minmax(260px,1fr)] md:grid-flow-col">
        {Array.from({ length: 4 }, (_, i) => (
          <Skeleton key={i} className="h-72 rounded-lg" />
        ))}
      </div>
    )
  }
  if (tasks.error && !tasks.data) return <div className="p-6"><ErrorState error={tasks.error} onRetry={() => tasks.refetch()} /></div>
  if (tasks.data.length === 0) {
    return (
      <div className="p-6">
        <EmptyState icon={ListTodo} title="No tasks yet" action={canAdd && <Button onClick={newTask}>Create the first task</Button>}>
          Describe what done looks like. The group's runners pick tasks up in priority order.
        </EmptyState>
      </div>
    )
  }

  return (
    <div
      className={cn(
        "flex flex-1 flex-col gap-3 p-3 md:flex-row md:overflow-x-auto",
        // Headers above: (site nav +) page header + tabs. Visitors get the site column.
        publicMode ? cn(SITE_COLUMN, "py-3 md:h-[calc(100svh-9rem)]") : "md:h-[calc(100svh-6.5rem)]",
      )}
    >
      {board.columns.map((c) => {
        // Empty columns (other than the queue) fold into a slim strip, so the
        // ones with work get the room.
        if (c.tasks.length === 0 && c.status !== "queued") {
          return (
            <section
              key={c.status}
              title={`${c.title}: nothing here`}
              className="flex shrink-0 items-center gap-2 rounded-lg bg-muted/50 px-3 py-2.5 md:w-10 md:flex-col md:px-0 md:py-3"
            >
              <StatusIcon status={c.status} />
              <span className="text-[13px] font-medium text-muted-foreground md:[writing-mode:vertical-rl]">{c.title}</span>
              <span className="text-[13px] text-muted-foreground tabular-nums">0</span>
            </section>
          )
        }
        const shown = c.status === "done" ? c.tasks.slice(0, MAX_DONE) : c.tasks
        return (
          <section key={c.status} className="flex min-h-0 min-w-0 flex-col rounded-xl bg-muted/60 md:min-w-[248px] md:flex-1">
            <header className="flex h-10 shrink-0 items-center gap-2 px-3">
              <StatusIcon status={c.status} />
              <span className="text-[13px] font-medium">{c.title}</span>
              <span className="rounded-full bg-background px-1.5 text-[11px] leading-[18px] font-medium text-muted-foreground tabular-nums shadow-xs">
                {c.tasks.length}
              </span>
              {c.status === "queued" && canAdd && (
                <Button variant="ghost" size="icon" className="ml-auto size-6 text-muted-foreground" onClick={newTask} aria-label="New task">
                  <Plus />
                </Button>
              )}
            </header>
            <div className="flex min-h-0 flex-col gap-1.5 overflow-y-auto px-1.5 pb-1.5">
              {shown.map((t) => (
                <TaskCard key={t.number} task={t} />
              ))}
              {c.tasks.length > shown.length && (
                <p className="px-2 py-1 text-xs text-muted-foreground">+{c.tasks.length - shown.length} older in List view</p>
              )}
            </div>
          </section>
        )
      })}
    </div>
  )
}
