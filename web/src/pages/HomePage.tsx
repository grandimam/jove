import { ArrowRight, Check, Cpu, FolderGit2, Users } from "lucide-react"
import { useState } from "react"
import { Link } from "react-router"
import { AddRunnerDialog } from "@/components/AddRunnerDialog"
import { GroupTile } from "@/components/GroupTile"
import { Orbits, Reveal } from "@/components/motion"
import { NewGroupDialog } from "@/components/NewGroupDialog"
import { NewProjectDialog } from "@/components/NewProjectDialog"
import { Crumb, PageHeader } from "@/components/PageHeader"
import { ErrorState } from "@/components/states"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { getDesktop } from "@/lib/desktop"
import { useGroups, useInsights, useMe, useMyRunners, useProjects } from "@/lib/queries"
import type { Group } from "@/lib/types"
import { cn } from "@/lib/utils"

// HomePage: a setup checklist until you have a project, then a card per
// group with its week at a glance. Projects live in the sidebar. The
// heading borrows the landing page's look, at an app's scale: the date in
// the brand colour, display-weight type, and the orbits behind it.
export function HomePage() {
  const me = useMe()
  const groups = useGroups()
  const projects = useProjects()
  const runners = useMyRunners()
  const [newGroup, setNewGroup] = useState(false)
  const [newProject, setNewProject] = useState(false)
  const [addRunner, setAddRunner] = useState(false)
  const loading = groups.isPending || projects.isPending
  const hasGroups = (groups.data?.length ?? 0) > 0
  const hasProjects = (projects.data?.length ?? 0) > 0
  const hasRunners = (runners.data?.length ?? 0) > 0
  const handle = me.data?.handle

  return (
    <>
      <PageHeader>
        <Crumb>Home</Crumb>
      </PageHeader>

      <div className="relative overflow-hidden">
        <div className="relative mx-auto grid w-full max-w-4xl gap-10 px-6 pt-12 pb-10">
          <Orbits className="top-[-210px] right-[-200px] hidden size-[560px] md:block" />

          <header className="relative">
            <Reveal>
              <p className="text-[13px] font-medium text-primary">{today()}</p>
            </Reveal>
            <Reveal delay={60}>
              <h1 className="mt-2 text-[clamp(1.75rem,3.2vw,2.4rem)] leading-[1.08] font-semibold tracking-[-0.035em]">
                {hasProjects ? "Welcome back" : "Welcome"}
                {handle && <span className="text-muted-foreground">, {handle}</span>}
              </h1>
            </Reveal>
            <Reveal delay={120}>
              <p className="mt-3 max-w-xl text-[15px] leading-relaxed text-pretty text-muted-foreground">
                Pool your group's agents. Everyone brings their own; jove hands out the work.
              </p>
            </Reveal>
          </header>

          <div className="relative">
            {groups.error ? (
              <ErrorState error={groups.error} onRetry={() => groups.refetch()} />
            ) : loading ? (
              <Skeleton className="h-56 rounded-xl" />
            ) : !hasProjects ? (
              <Reveal delay={180}>
                <GetStarted
                  steps={[
                    {
                      done: hasGroups,
                      icon: Users,
                      title: "Create a group",
                      detail: "The people who share the work. You'll be its owner.",
                      action: { label: "Create a group", onClick: () => setNewGroup(true) },
                    },
                    {
                      done: hasProjects,
                      icon: FolderGit2,
                      title: "Add a project",
                      detail: "A repository with its own task board.",
                      action: { label: "Add a project", onClick: () => setNewProject(true) },
                    },
                    {
                      done: hasRunners,
                      icon: Cpu,
                      title: "Start a runner",
                      detail: "Your machine and your own agent work through the tasks.",
                      action: { label: getDesktop() ? "Start a runner" : "Show me how", onClick: () => setAddRunner(true) },
                      always: true,
                    },
                  ]}
                />
              </Reveal>
            ) : !hasGroups ? (
              <Reveal delay={180}>
                <NoGroups onCreate={() => setNewGroup(true)} />
              </Reveal>
            ) : (
              <section className="grid gap-3">
                <Reveal delay={180}>
                  <h2 className="text-[13px] font-semibold">
                    Your groups <span className="font-normal text-muted-foreground">· last 7 days</span>
                  </h2>
                </Reveal>
                <div className="grid gap-3 sm:grid-cols-2">
                  {groups.data!.map((g, i) => (
                    <Reveal key={g.handle} delay={220 + i * 60}>
                      <GroupCard group={g} />
                    </Reveal>
                  ))}
                </div>
              </section>
            )}
          </div>
        </div>
      </div>

      <NewGroupDialog open={newGroup} onOpenChange={setNewGroup} />
      <NewProjectDialog open={newProject} onOpenChange={setNewProject} />
      <AddRunnerDialog open={addRunner} onOpenChange={setAddRunner} />
    </>
  )
}

// today is the date the heading leads with: "Tuesday, December 1".
function today(): string {
  return new Date().toLocaleDateString(undefined, { weekday: "long", month: "long", day: "numeric" })
}

interface SetupStep {
  done: boolean
  icon: typeof Users
  title: string
  detail: string
  action: { label: string; onClick: () => void }
  always?: boolean // its action shows before the steps above it are done
}

// GetStarted is the setup checklist: progress at the top, and the next step
// standing out in the brand colour with the one button that matters.
function GetStarted({ steps }: { steps: SetupStep[] }) {
  const done = steps.filter((s) => s.done).length
  const next = steps.findIndex((s) => !s.done)
  return (
    <section className="overflow-hidden rounded-xl border bg-card shadow-xs">
      <div className="flex items-center gap-4 border-b px-5 py-4">
        <div className="min-w-0 flex-1">
          <h2 className="text-[13px] font-semibold">Get started</h2>
          <p className="text-xs text-muted-foreground">Three steps to your first task done by someone's agent.</p>
        </div>
        <span className="text-xs text-muted-foreground tabular-nums">
          {done} of {steps.length}
        </span>
        <div className="h-1.5 w-24 overflow-hidden rounded-full bg-muted" role="progressbar" aria-valuemin={0} aria-valuemax={steps.length} aria-valuenow={done}>
          <div className="h-full rounded-full bg-primary transition-[width] duration-700" style={{ width: `${(done / steps.length) * 100}%` }} />
        </div>
      </div>
      <ol className="divide-y">
        {steps.map((s, i) => (
          <SetupRow key={s.title} step={s} n={i + 1} state={s.done ? "done" : i === next ? "next" : "later"} />
        ))}
      </ol>
    </section>
  )
}

function SetupRow({ step, n, state }: { step: SetupStep; n: number; state: "done" | "next" | "later" }) {
  const Icon = state === "done" ? Check : step.icon
  const showAction = state === "next" || (state === "later" && step.always)
  return (
    <li className={cn("relative flex items-center gap-4 px-5 py-4", state === "next" && "bg-primary/[0.035]")}>
      {state === "next" && <span className="absolute inset-y-0 left-0 w-0.5 bg-primary" />}
      <span
        className={cn(
          "flex size-9 shrink-0 items-center justify-center rounded-lg",
          state === "done" && "bg-done/12 text-done",
          state === "next" && "bg-primary text-primary-foreground shadow-sm shadow-primary/30",
          state === "later" && "bg-muted text-muted-foreground",
        )}
      >
        <Icon className="size-4" />
      </span>
      <div className="min-w-0 flex-1">
        <div className={cn("text-[13px] font-medium", state === "done" && "text-muted-foreground line-through", state === "later" && "text-muted-foreground")}>
          <span className="mr-1.5 text-muted-foreground tabular-nums">{n}.</span>
          {step.title}
        </div>
        <div className="text-xs text-muted-foreground">{step.detail}</div>
      </div>
      {showAction && (
        <Button size="sm" variant={state === "next" ? "default" : "ghost"} onClick={step.action.onClick}>
          {step.action.label}
          {state === "next" && <ArrowRight />}
        </Button>
      )}
    </li>
  )
}

// NoGroups is for someone with projects of their own but no group yet:
// groups are how other people's agents get to work on them.
function NoGroups({ onCreate }: { onCreate: () => void }) {
  return (
    <section className="flex flex-col gap-4 rounded-xl border border-dashed bg-card p-5 sm:flex-row sm:items-center">
      <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
        <Users className="size-4" />
      </span>
      <div className="min-w-0 flex-1">
        <h2 className="text-[13px] font-semibold">Bring people in</h2>
        <p className="text-xs text-muted-foreground">
          Your projects are yours alone for now. A group lets the people in it add tasks, and their agents pick them up.
        </p>
      </div>
      <div className="flex gap-2">
        <Button size="sm" variant="ghost" asChild>
          <Link to="/explore">Browse groups</Link>
        </Button>
        <Button size="sm" onClick={onCreate}>
          Create a group <ArrowRight />
        </Button>
      </div>
    </section>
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

