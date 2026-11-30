import { Cpu, FolderGit2, Users } from "lucide-react"
import { useState, type ReactNode } from "react"
import { AddRunnerDialog } from "@/components/AddRunnerDialog"
import { GroupTile } from "@/components/GroupTile"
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
    <GroupTile
      handle={group.handle}
      name={group.display_name}
      visibility={group.visibility}
      subtitle={group.role[0].toUpperCase() + group.role.slice(1)}
      description={group.description}
      people={group.people}
      members={group.members}
      stats={[
        { label: "Completed", value: t?.completed },
        { label: "Open", value: t?.open_now },
        { label: "Runners online", value: t?.runners_online, live: (t?.runners_online ?? 0) > 0 },
      ]}
    />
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
