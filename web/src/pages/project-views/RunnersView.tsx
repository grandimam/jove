import { Cpu, Plus } from "lucide-react"
import { usePageClass } from "@/components/mode"
import { useState } from "react"
import { Link } from "react-router"
import { AddRunnerDialog } from "@/components/AddRunnerDialog"
import { Tag } from "@/components/badges"
import { Avatar } from "@/components/icons"
import { EmptyState } from "@/components/states"
import { Button } from "@/components/ui/button"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { capsLabel, restingFor, runnerState, sandboxLabel } from "@/lib/runners"
import { ago } from "@/lib/time"
import type { Runner } from "@/lib/types"
import { cn } from "@/lib/utils"
import { useProject } from "@/pages/project"

export function RunnersView() {
  const pageClass = usePageClass("mx-auto grid w-full max-w-5xl gap-5 p-6", "grid gap-5 py-6")
  const { owner, project, runners, canRun } = useProject()
  const [adding, setAdding] = useState(false)
  const list = runners.data ?? []
  const online = list.filter((r) => r.online).length

  return (
    <div className={pageClass}>
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="text-[15px] font-semibold">Runners</h2>
          <p className="text-muted-foreground">
            Machines working on this project's tasks, each with its owner's own agent.
            {list.length > 0 && ` ${online} of ${list.length} online.`}
          </p>
        </div>
        {canRun && (
          <Button size="sm" variant="outline" onClick={() => setAdding(true)}>
            <Plus /> Add a runner
          </Button>
        )}
      </div>

      {list.length === 0 ? (
        <EmptyState icon={Cpu} title="No runners yet" action={canRun && <Button onClick={() => setAdding(true)}>Add a runner</Button>}>
          Tasks wait in the queue until someone starts a runner for this project.
        </EmptyState>
      ) : (
        <div className="rounded-lg border">
          <Table>
            <TableHeader>
              <TableRow className="text-xs">
                <TableHead>Runner</TableHead>
                <TableHead>Status</TableHead>
                <TableHead>Agent</TableHead>
                <TableHead>Takes</TableHead>
                <TableHead>Working on</TableHead>
                <TableHead className="text-right">Last seen</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {list.map((r) => {
                const state = runnerState(r)
                const rest = restingFor(r)
                const caps = capsLabel(r)
                const n = r.current?.split("#").pop()
                return (
                  <TableRow key={r.name} className="text-[13px]">
                    <TableCell>
                      <span className="flex items-center gap-2 font-medium">
                        <Avatar name={r.name} />
                        {r.name}
                      </span>
                      {caps && <span className="mt-0.5 block pl-7 text-xs text-muted-foreground">Caps: {caps}</span>}
                    </TableCell>
                    <TableCell>
                      <span className="inline-flex items-center gap-1.5 capitalize">
                        <span
                          className={cn(
                            "size-2 rounded-full",
                            state === "busy" && "animate-pulse bg-running",
                            state === "idle" && "bg-review",
                            state === "resting" && "bg-running/50",
                            state === "offline" && "bg-muted-foreground/50",
                          )}
                        />
                        {state}
                      </span>
                      {state === "resting" && rest && <span className="block text-xs text-muted-foreground">{rest}</span>}
                    </TableCell>
                    <TableCell className="text-muted-foreground">
                      {r.agent}
                      <SandboxLabel runner={r} />
                    </TableCell>
                    <TableCell>
                      <Takes runner={r} />
                    </TableCell>
                    <TableCell>
                      {r.current && n ? (
                        <Link to={`/${owner}/${project}?task=${n}`} className="hover:underline">
                          #{n}
                        </Link>
                      ) : (
                        <span className="text-muted-foreground">—</span>
                      )}
                    </TableCell>
                    <TableCell className="text-right text-muted-foreground">{r.last_seen_at ? ago(r.last_seen_at) : "never"}</TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        </div>
      )}
      <AddRunnerDialog open={adding} onOpenChange={setAdding} project={`${owner}/${project}`} />
    </div>
  )
}

// SandboxLabel says how the runner confines its agent to each task.
function SandboxLabel({ runner }: { runner: Runner }) {
  const label = sandboxLabel(runner)
  if (!label) return null
  const boxed = runner.sandbox !== "none"
  const title = boxed
    ? "Tasks run in a sandbox: the agent sees only the task's clone"
    : runner.unsafe_no_sandbox
      ? "Tasks run without a sandbox, public groups' included (--unsafe-no-sandbox)"
      : "Tasks run without a sandbox, so it takes no public groups' tasks"
  return (
    <span
      title={title}
      className={cn("mt-0.5 block text-xs", boxed ? "text-muted-foreground" : "text-running")}
    >
      {label}
    </span>
  )
}

// Takes shows which tasks a runner picks up: any, or those with its tags.
function Takes({ runner }: { runner: Runner }) {
  if (!runner.tags?.length) return <span className="text-muted-foreground">Any task</span>
  return (
    <span className="flex flex-wrap items-center gap-1">
      {runner.tags.map((t) => (
        <Tag key={t}>{t}</Tag>
      ))}
      {runner.include_untagged && <span className="text-xs text-muted-foreground">+ untagged</span>}
    </span>
  )
}
