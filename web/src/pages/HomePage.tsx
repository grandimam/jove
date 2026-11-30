import { ChevronRight, Cpu, FolderGit2, Globe, Lock, Users } from "lucide-react"
import { useState, type ReactNode } from "react"
import { Link } from "react-router"
import { AddRunnerDialog } from "@/components/AddRunnerDialog"
import { GroupMark } from "@/components/icons"
import { NewGroupDialog } from "@/components/NewGroupDialog"
import { NewProjectDialog } from "@/components/NewProjectDialog"
import { Crumb, PageHeader } from "@/components/PageHeader"
import { ErrorState } from "@/components/states"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useGroups, useInsights, useMe, useProjects } from "@/lib/queries"
import type { Group } from "@/lib/types"
import { cn } from "@/lib/utils"

// HomePage: a setup checklist until you have a project, then a card per
// group with its week at a glance. Projects live in the sidebar.
export function HomePage() {
  const me = useMe()
  const groups = useGroups()
  const projects = useProjects()
  const [newGroup, setNewGroup] = useState(false)
  const [newProject, setNewProject] = useState(false)
  const [addRunner, setAddRunner] = useState(false)
  const loading = groups.isPending || projects.isPending
  const hasGroups = (groups.data?.length ?? 0) > 0
  const hasProjects = (projects.data?.length ?? 0) > 0

  return (
    <>
      <PageHeader>
        <Crumb>Home</Crumb>
      </PageHeader>

      <div className="mx-auto grid w-full max-w-4xl gap-8 p-6">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">Welcome, {me.data?.handle}</h1>
          <p className="text-muted-foreground">Pool your group's agents. Everyone brings their own; jove hands out the work.</p>
        </div>

        {groups.error ? (
          <ErrorState error={groups.error} onRetry={() => groups.refetch()} />
        ) : loading ? (
          <Skeleton className="h-40 rounded-lg" />
        ) : !hasProjects ? (
          <div className="grid gap-2">
            <h2 className="text-[13px] font-semibold">Get started</h2>
            <div className="divide-y rounded-lg border bg-card">
              <Step n={1} done={hasGroups} icon={Users} title="Create a group" detail="The people who share the work. You'll be its owner.">
                {!hasGroups && (
                  <Button size="sm" onClick={() => setNewGroup(true)}>
                    Create
                  </Button>
                )}
              </Step>
              <Step n={2} done={hasProjects} icon={FolderGit2} title="Add a project" detail="A repository with its own task board.">
                {hasGroups && (
                  <Button size="sm" onClick={() => setNewProject(true)}>
                    Add
                  </Button>
                )}
              </Step>
              <Step n={3} done={false} icon={Cpu} title="Start a runner" detail="Your machine and your own agent work through the tasks.">
                <Button size="sm" variant="ghost" onClick={() => setAddRunner(true)}>
                  Show me how
                </Button>
              </Step>
            </div>
          </div>
        ) : (
          <section className="grid gap-2">
            <h2 className="text-[13px] font-semibold">Your groups · last 7 days</h2>
            <div className="grid gap-3 sm:grid-cols-2">
              {groups.data!.map((g) => (
                <GroupCard key={g.handle} group={g} />
              ))}
            </div>
          </section>
        )}
      </div>

      <NewGroupDialog open={newGroup} onOpenChange={setNewGroup} />
      <NewProjectDialog open={newProject} onOpenChange={setNewProject} />
      <AddRunnerDialog open={addRunner} onOpenChange={setAddRunner} />
    </>
  )
}

function GroupCard({ group }: { group: Group }) {
  const insights = useInsights(group.handle, undefined, 7)
  const t = insights.data?.totals
  return (
    <Link to={`/${group.handle}`} className="group/card rounded-lg border bg-card p-4 transition-colors hover:border-foreground/15">
      <div className="flex items-center gap-2.5">
        <GroupMark handle={group.handle} className="size-7 rounded-md text-xs" />
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-1.5 text-[13px] font-medium">
            <span className="truncate">{group.display_name || group.handle}</span>
            {group.visibility === "public" ? (
              <Globe className="size-3 shrink-0 text-muted-foreground" />
            ) : (
              <Lock className="size-3 shrink-0 text-muted-foreground" />
            )}
          </div>
          <div className="text-xs text-muted-foreground capitalize">{group.role}</div>
        </div>
        <ChevronRight className="size-4 text-muted-foreground transition-transform group-hover/card:translate-x-0.5" />
      </div>
      <div className="mt-4 grid grid-cols-3 gap-2">
        <Stat label="Completed" value={t?.completed} />
        <Stat label="Open" value={t?.open_now} />
        <Stat label="Runners" value={t ? `${t.runners_online}/${t.runners}` : undefined} />
      </div>
    </Link>
  )
}

function Stat({ label, value }: { label: string; value?: ReactNode }) {
  return (
    <div>
      <div className="text-lg font-semibold tabular-nums">{value ?? <Skeleton className="h-6 w-8" />}</div>
      <div className="text-xs text-muted-foreground">{label}</div>
    </div>
  )
}

function Step({
  n,
  done,
  icon: Icon,
  title,
  detail,
  children,
}: {
  n: number
  done: boolean
  icon: typeof Users
  title: string
  detail: string
  children?: ReactNode
}) {
  return (
    <div className="flex items-center gap-4 px-4 py-3">
      <span
        className={cn(
          "flex size-7 shrink-0 items-center justify-center rounded-full border text-xs font-medium",
          done && "border-done bg-done text-white",
        )}
      >
        {done ? "✓" : n}
      </span>
      <Icon className="size-4 shrink-0 text-muted-foreground" />
      <div className="min-w-0 flex-1">
        <div className={cn("text-[13px] font-medium", done && "text-muted-foreground line-through")}>{title}</div>
        <div className="text-xs text-muted-foreground">{detail}</div>
      </div>
      {children}
    </div>
  )
}
