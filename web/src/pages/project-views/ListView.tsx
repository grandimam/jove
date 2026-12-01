import { ChevronRight, ListTodo } from "lucide-react"
import { usePageClass } from "@/components/mode"
import { useMemo } from "react"
import { Link } from "react-router"
import { Tag } from "@/components/badges"
import { Avatar, PriorityIcon, StatusIcon } from "@/components/icons"
import { PRIndicator } from "@/components/pr"
import { EmptyState, ErrorState } from "@/components/states"
import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { Skeleton } from "@/components/ui/skeleton"
import { byStatus, STATUS_TITLES } from "@/lib/board"
import { ago } from "@/lib/time"
import type { Task, TaskStatus } from "@/lib/types"
import { useProject } from "@/pages/project"

// What needs a person's eyes comes first.
const ORDER: TaskStatus[] = ["running", "review", "failed", "queued", "done", "canceled"]

export function ListView() {
  const pageClass = usePageClass("pb-10", "pb-10")
  const { tasks, newTask, canAdd } = useProject()
  const groups = useMemo(() => byStatus(tasks.data ?? []), [tasks.data])

  if (tasks.isPending) {
    return (
      <div className="grid gap-px p-3">
        {Array.from({ length: 8 }, (_, i) => (
          <Skeleton key={i} className="h-9" />
        ))}
      </div>
    )
  }
  if (tasks.error && !tasks.data) return <div className="p-6"><ErrorState error={tasks.error} onRetry={() => tasks.refetch()} /></div>
  if (tasks.data.length === 0) {
    return (
      <div className="p-6">
        <EmptyState icon={ListTodo} title="No tasks yet" action={canAdd && <Button onClick={newTask}>Create the first task</Button>} />
      </div>
    )
  }

  return (
    <div className={pageClass}>
      {ORDER.filter((s) => groups[s].length > 0).map((s) => (
        <Collapsible key={s} defaultOpen={s !== "canceled"} className="group/list">
          <CollapsibleTrigger className="flex h-9 w-full items-center gap-2 border-b bg-muted/40 px-4 text-left text-[13px] hover:bg-muted/70">
            <ChevronRight className="size-3.5 text-muted-foreground transition-transform group-data-[state=open]/list:rotate-90" />
            <StatusIcon status={s} />
            <span className="font-medium">{STATUS_TITLES[s]}</span>
            <span className="text-muted-foreground tabular-nums">{groups[s].length}</span>
          </CollapsibleTrigger>
          <CollapsibleContent>
            {groups[s].map((t) => (
              <Row key={t.number} task={t} />
            ))}
          </CollapsibleContent>
        </Collapsible>
      ))}
    </div>
  )
}

function Row({ task }: { task: Task }) {
  return (
    <Link
      to={`?task=${task.number}`}
      className="flex h-10 items-center gap-3 border-b px-4 text-[13px] outline-none hover:bg-accent/50 focus-visible:bg-accent"
    >
      <PriorityIcon priority={task.priority} />
      <span className="w-10 shrink-0 text-muted-foreground tabular-nums">#{task.number}</span>
      <StatusIcon status={task.status} />
      <span className="min-w-0 flex-1 truncate font-medium">{task.title}</span>
      <span className="hidden shrink-0 gap-1 md:flex">
        {task.tags.map((t) => (
          <Tag key={t}>{t}</Tag>
        ))}
      </span>
      {task.status === "running" && task.runner && (
        <span className="hidden shrink-0 items-center gap-1.5 text-xs text-muted-foreground lg:flex">
          <Avatar name={task.runner} className="size-4 text-[9px]" />
          {task.runner}
        </span>
      )}
      {task.pr && <PRIndicator pr={task.pr} />}
      <span className="w-16 shrink-0 text-right text-xs text-muted-foreground">{ago(task.updated_at)}</span>
    </Link>
  )
}
