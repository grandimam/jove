import { Link } from "react-router"
import { Tag } from "@/components/badges"
import { Avatar, PriorityIcon, StatusIcon } from "@/components/icons"
import { PRIndicator } from "@/components/pr"
import type { Task } from "@/lib/types"
import { cn } from "@/lib/utils"

export function TaskCard({ task }: { task: Task }) {
  return (
    <Link
      to={`?task=${task.number}`}
      className={cn(
        "group block rounded-lg border bg-card px-3 py-2.5 shadow-xs outline-none transition-[border-color,box-shadow,transform] duration-150",
        "hover:-translate-y-px hover:border-foreground/15 hover:shadow-sm focus-visible:ring-2 focus-visible:ring-ring/50",
        // The task an agent is working on now stands out from the rest of its column.
        task.status === "running" && "border-running/45 ring-3 ring-running/10",
      )}
    >
      <div className="flex items-center gap-2 text-xs text-muted-foreground">
        <span className="tabular-nums">#{task.number}</span>
        <span className="ml-auto flex min-w-0 items-center gap-2">
          {task.status === "running" && task.runner && (
            <span className="flex min-w-0 items-center gap-1.5">
              <span className="truncate">{task.runner}</span>
              <Avatar name={task.runner} className="size-4 text-[9px]" />
            </span>
          )}
          {task.pr && <PRIndicator pr={task.pr} />}
        </span>
      </div>
      <div className="mt-1.5 flex items-start gap-2">
        <StatusIcon status={task.status} className="mt-[2px]" />
        <p className="min-w-0 text-[13px] leading-snug font-medium break-words">{task.title}</p>
      </div>
      <div className="mt-2.5 flex flex-wrap items-center gap-1.5">
        <PriorityIcon priority={task.priority} />
        {task.tags.map((t) => (
          <Tag key={t}>{t}</Tag>
        ))}
        {task.attempts > 1 && <Tag>{`attempt ${task.attempts}`}</Tag>}
      </div>
    </Link>
  )
}
