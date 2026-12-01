import { BarChart3 } from "lucide-react"
import { useState, type ReactNode } from "react"
import { Link } from "react-router"
import { Avatar } from "@/components/icons"
import { ThroughputChart } from "@/components/insights/ThroughputChart"
import { EmptyState, ErrorState } from "@/components/states"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { useInsights } from "@/lib/queries"
import { formatMS } from "@/lib/time"
import type { Insights } from "@/lib/types"
import { cn } from "@/lib/utils"

const RANGES = [7, 30, 90]

// InsightsView shows who did what across a group, or within one project.
export function InsightsView({ owner, project }: { owner: string; project?: string }) {
  const [days, setDays] = useState(30)
  const insights = useInsights(owner, project, days)

  return (
    <div className="grid gap-5">
      <div className="flex items-center justify-between gap-3">
        <h2 className="text-lg font-semibold tracking-tight">Activity</h2>
        <div className="inline-flex rounded-md border p-0.5" role="radiogroup" aria-label="Time range">
          {RANGES.map((r) => (
            <button
              key={r}
              role="radio"
              aria-checked={days === r}
              onClick={() => setDays(r)}
              className={cn(
                "rounded px-2.5 py-0.5 text-xs text-muted-foreground transition-colors hover:text-foreground",
                days === r && "bg-accent font-medium text-foreground",
              )}
            >
              {r}d
            </button>
          ))}
        </div>
      </div>

      {insights.error && !insights.data ? (
        <ErrorState error={insights.error} onRetry={() => insights.refetch()} />
      ) : !insights.data ? (
        <div className="grid gap-4">
          <Skeleton className="h-20 rounded-lg" />
          <Skeleton className="h-64 rounded-lg" />
        </div>
      ) : (
        <Body data={insights.data} owner={owner} project={project} />
      )}
    </div>
  )
}

function Body({ data, owner, project }: { data: Insights; owner: string; project?: string }) {
  const t = data.totals
  const finished = t.completed + t.failed
  const nothing = t.claimed === 0 && t.created === 0

  return (
    <>
      <div className="grid grid-cols-2 gap-px overflow-hidden rounded-xl border bg-border shadow-xs md:grid-cols-5">
        <Tile label="Completed" value={t.completed} detail={`${t.failed} failed`} />
        <Tile label="Success rate" value={finished ? `${Math.round((t.completed / finished) * 100)}%` : "—"} detail="of finished attempts" />
        <Tile label="Avg wait" value={t.avg_wait_ms ? formatMS(t.avg_wait_ms) : "—"} detail="queued → picked up" />
        <Tile label="Agent time" value={formatMS(t.agent_time_ms)} detail={`${t.claimed} attempts`} />
        <Tile label="Runners online" value={`${t.runners_online}/${t.runners}`} detail={`${t.open_now} tasks open`} />
      </div>

      <Panel title="Finished per day" toggle>
        {(asTable) =>
          asTable ? (
            <Table>
              <TableHeader>
                <TableRow className="text-xs">
                  <TableHead>Day</TableHead>
                  <TableHead className="text-right">Created</TableHead>
                  <TableHead className="text-right">Completed</TableHead>
                  <TableHead className="text-right">Failed</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {[...data.daily].reverse().map((d) => (
                  <TableRow key={d.day} className="text-[13px] tabular-nums">
                    <TableCell>{d.day}</TableCell>
                    <TableCell className="text-right">{d.created}</TableCell>
                    <TableCell className="text-right">{d.completed}</TableCell>
                    <TableCell className="text-right">{d.failed}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          ) : (
            <div className="px-4 pt-3 pb-1">
              <ThroughputChart days={data.daily} />
            </div>
          )
        }
      </Panel>

      {nothing ? (
        <EmptyState icon={BarChart3} title="Nothing happened in this range">
          Once runners pick up tasks, you'll see who did what here.
        </EmptyState>
      ) : (
        <>
          <Panel title="Who did the work">
            {() => <PeopleTable data={data} />}
          </Panel>
          <Panel title="Runners">
            {() => <RunnersTable data={data} />}
          </Panel>
        </>
      )}

      {!project && data.projects.length > 0 && (
        <Panel title="By project">
          {() => (
            <Table>
              <TableHeader>
                <TableRow className="text-xs">
                  <TableHead>Project</TableHead>
                  <TableHead className="text-right">Created</TableHead>
                  <TableHead className="text-right">Completed</TableHead>
                  <TableHead className="text-right">Failed</TableHead>
                  <TableHead className="text-right">Open now</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {data.projects.map((p) => (
                  <TableRow key={p.project} className="text-[13px] tabular-nums">
                    <TableCell>
                      <Link to={`/${p.project}`} className="font-medium hover:underline">
                        {p.project.slice(owner.length + 1)}
                      </Link>
                    </TableCell>
                    <TableCell className="text-right">{p.created}</TableCell>
                    <TableCell className="text-right">{p.completed}</TableCell>
                    <TableCell className="text-right">{p.failed}</TableCell>
                    <TableCell className="text-right">{p.open}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </Panel>
      )}
    </>
  )
}

function PeopleTable({ data }: { data: Insights }) {
  const max = Math.max(1, ...data.people.map((p) => p.completed))
  return (
    <Table>
      <TableHeader>
        <TableRow className="text-xs">
          <TableHead>Member</TableHead>
          <TableHead className="w-[30%]">Completed</TableHead>
          <TableHead className="text-right">Picked up</TableHead>
          <TableHead className="text-right">Failed</TableHead>
          <TableHead className="text-right">Success</TableHead>
          <TableHead className="text-right">Agent time</TableHead>
          <TableHead className="text-right">Asked for</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {data.people.map((p) => {
          const finished = p.completed + p.failed
          return (
            <TableRow key={p.handle} className="text-[13px] tabular-nums">
              <TableCell>
                <span className="flex items-center gap-2 font-medium">
                  <Avatar name={p.handle} />
                  {p.handle}
                  {p.runners > 0 && (
                    <span className="text-xs font-normal text-muted-foreground">
                      {p.runners} runner{p.runners === 1 ? "" : "s"}
                    </span>
                  )}
                </span>
              </TableCell>
              <TableCell>
                <span className="flex items-center gap-2">
                  <span className="w-6 text-right">{p.completed}</span>
                  <span className="h-1.5 flex-1 rounded-full bg-muted">
                    <span className="block h-full rounded-full bg-done" style={{ width: `${(p.completed / max) * 100}%` }} />
                  </span>
                </span>
              </TableCell>
              <TableCell className="text-right">{p.claimed}</TableCell>
              <TableCell className="text-right">{p.failed}</TableCell>
              <TableCell className="text-right">{finished ? `${Math.round((p.completed / finished) * 100)}%` : "—"}</TableCell>
              <TableCell className="text-right">{p.agent_time_ms ? formatMS(p.agent_time_ms) : "—"}</TableCell>
              <TableCell className="text-right">{p.requested}</TableCell>
            </TableRow>
          )
        })}
      </TableBody>
    </Table>
  )
}

function RunnersTable({ data }: { data: Insights }) {
  if (data.runners.length === 0) {
    return <p className="px-4 py-6 text-center text-xs text-muted-foreground">No runner picked up work in this range.</p>
  }
  return (
    <Table>
      <TableHeader>
        <TableRow className="text-xs">
          <TableHead>Runner</TableHead>
          <TableHead>Agent</TableHead>
          <TableHead className="text-right">Picked up</TableHead>
          <TableHead className="text-right">Completed</TableHead>
          <TableHead className="text-right">Failed</TableHead>
          <TableHead className="text-right">Lost</TableHead>
          <TableHead className="text-right">Agent time</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {data.runners.map((r) => (
          <TableRow key={r.name} className="text-[13px] tabular-nums">
            <TableCell>
              <span className="flex items-center gap-2 font-medium">
                <span className={cn("size-2 rounded-full", r.online ? "bg-review" : "bg-muted-foreground/40")} />
                {r.name}
              </span>
            </TableCell>
            <TableCell className="text-muted-foreground">{r.agent}</TableCell>
            <TableCell className="text-right">{r.claimed}</TableCell>
            <TableCell className="text-right">{r.completed}</TableCell>
            <TableCell className="text-right">{r.failed}</TableCell>
            <TableCell className="text-right" title="Handed back or stopped responding">
              {r.expired + r.released}
            </TableCell>
            <TableCell className="text-right">{r.agent_time_ms ? formatMS(r.agent_time_ms) : "—"}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

function Tile({ label, value, detail }: { label: string; value: ReactNode; detail?: string }) {
  return (
    <div className="bg-card px-4 py-3">
      <div className="text-xs text-muted-foreground">{label}</div>
      <div className="mt-1 text-2xl font-semibold tracking-[-0.02em] tabular-nums">{value}</div>
      {detail && <div className="mt-0.5 text-xs text-muted-foreground">{detail}</div>}
    </div>
  )
}

function Panel({ title, toggle, children }: { title: string; toggle?: boolean; children: (asTable: boolean) => ReactNode }) {
  const [asTable, setAsTable] = useState(false)
  return (
    <section className="overflow-hidden rounded-xl border bg-card shadow-xs">
      <header className="flex h-10 items-center justify-between border-b px-4">
        <h3 className="text-[13px] font-medium">{title}</h3>
        {toggle && (
          <Button variant="ghost" size="sm" className="h-6 text-xs text-muted-foreground" onClick={() => setAsTable((v) => !v)}>
            {asTable ? "Chart" : "Table"}
          </Button>
        )}
      </header>
      {children(asTable)}
    </section>
  )
}
