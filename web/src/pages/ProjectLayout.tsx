import { LogIn, Plus, UserPlus } from "lucide-react"
import { toast } from "sonner"
import { useEffect, useState } from "react"
import { Link, NavLink, Navigate, Outlet, useParams, useSearchParams } from "react-router"
import { Kbd } from "@/components/Kbd"
import { NewTaskDialog } from "@/components/NewTaskDialog"
import { Crumb, PageHeader } from "@/components/PageHeader"
import { TaskSheet } from "@/components/TaskSheet"
import { Button } from "@/components/ui/button"
import { APIError } from "@/lib/api"
import { usePublicMode } from "@/components/mode"
import { can, useGroup, useGroupMembership, useMe, useProjectRunners, useProjects, useTasks } from "@/lib/queries"
import { cn } from "@/lib/utils"
import { NotFoundPage } from "@/pages/NotFoundPage"
import type { ProjectContext } from "@/pages/project"

const TABS = [
  { to: "", label: "Board", end: true },
  { to: "list", label: "List" },
  { to: "runners", label: "Runners" },
  { to: "insights", label: "Insights" },
  { to: "settings", label: "Settings" },
]

export function ProjectLayout() {
  const { owner = "", project = "" } = useParams()
  const [params, setParams] = useSearchParams()
  const taskParam = params.get("task")
  const taskNumber = taskParam && /^\d+$/.test(taskParam) ? Number(taskParam) : undefined
  const tasks = useTasks(owner, project)
  const runners = useProjectRunners(owner, project)
  const projects = useProjects(owner)
  const group = useGroup(owner)
  const me = useMe()
  const publicMode = usePublicMode()
  const { join } = useGroupMembership(owner)
  const [newTask, setNewTask] = useState(false)
  // A personal project's owner is a person, not a group.
  const role = group.data?.role ?? (me.data?.handle === owner ? "owner" : "viewer")
  const canAdd = can.addTasks(role)
  const canRun = can.runTasks(role)

  // "c" or "n" opens the new-task dialog, unless you're typing somewhere.
  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (!canAdd) return
      const target = e.target as HTMLElement
      if (!["c", "n"].includes(e.key) || e.metaKey || e.ctrlKey || e.altKey || target.isContentEditable) return
      if (["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName) || target.closest("[role=dialog]")) return
      e.preventDefault()
      setNewTask(true)
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [canAdd])

  if (tasks.error instanceof APIError && tasks.error.status === 404) {
    return <NotFoundPage message={tasks.error.message} />
  }

  const online = runners.data?.filter((r) => r.online).length ?? 0
  const ctx: ProjectContext = {
    owner,
    project,
    info: projects.data?.find((p) => p.name === project),
    tasks,
    runners,
    newTask: () => setNewTask(true),
    canAdd,
    canRun,
  }

  return (
    <div className="flex min-h-svh flex-col">
      <PageHeader
        actions={
          <>
            <span className="hidden items-center gap-1.5 text-xs text-muted-foreground sm:inline-flex">
              <span className={cn("size-1.5 rounded-full", tasks.isError ? "bg-failed" : "bg-review")} />
              {tasks.isError ? "Reconnecting…" : "Live"}
            </span>
            <Link
              to="runners"
              className="hidden h-7 items-center gap-1.5 rounded-md border px-2 text-xs text-muted-foreground hover:bg-accent hover:text-foreground sm:inline-flex"
            >
              <span className={cn("size-1.5 rounded-full", online > 0 ? "bg-review" : "bg-muted-foreground/50")} />
              {online}/{runners.data?.length ?? 0} runners
            </Link>
            {canAdd ? (
              <Button size="sm" className="h-7" onClick={() => setNewTask(true)}>
                <Plus /> New task <Kbd>C</Kbd>
              </Button>
            ) : publicMode ? (
              <Button asChild size="sm" className="h-7">
                <a href={`/auth/github/login?return_to=${encodeURIComponent(`/${owner}/${project}`)}`}>
                  <LogIn /> Sign in to help
                </a>
              </Button>
            ) : role === "viewer" && group.data ? (
              <Button
                size="sm"
                className="h-7"
                disabled={join.isPending}
                onClick={() =>
                  join.mutate(undefined, {
                    onSuccess: () => toast.success(`You joined ${owner}`, { description: "Start a runner to work on its tasks." }),
                    onError: (e) => toast.error(e.message),
                  })
                }
              >
                <UserPlus /> Join to help
              </Button>
            ) : null}
          </>
        }
      >
        <Crumb to={`/${owner}`}>{owner}</Crumb>
        <Crumb>{project}</Crumb>
      </PageHeader>

      <div className="flex h-10 shrink-0 items-center gap-1 border-b px-3">
        {TABS.map((t) => (
          <NavLink
            key={t.label}
            to={t.to}
            end={t.end}
            className={({ isActive }) =>
              cn(
                "rounded-md px-2.5 py-1 text-[13px] text-muted-foreground transition-colors hover:bg-accent hover:text-foreground",
                isActive && "bg-accent font-medium text-foreground",
              )
            }
          >
            {t.label}
          </NavLink>
        ))}
      </div>

      <div className="flex min-h-0 flex-1 flex-col">
        <Outlet context={ctx} />
      </div>

      {canAdd && <NewTaskDialog open={newTask} onOpenChange={setNewTask} owner={owner} project={project} />}
      <TaskSheet
        owner={owner}
        project={project}
        readOnly={!canAdd}
        number={taskNumber}
        onClose={() =>
          setParams((p) => {
            p.delete("task")
            return p
          })
        }
      />
    </div>
  )
}

// LegacyTaskRedirect keeps old /owner/project/42 links working.
export function LegacyTaskRedirect() {
  const { owner = "", project = "", number = "" } = useParams()
  return <Navigate replace to={{ pathname: `/${owner}/${project}`, search: /^\d+$/.test(number) ? `?task=${number}` : "" }} />
}
