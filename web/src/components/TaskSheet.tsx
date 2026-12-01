import { ExternalLink, RotateCcw, XCircle } from "lucide-react"
import { lazy, Suspense, useEffect, useState } from "react"
import { toast } from "sonner"
import { StatusBadge, Tag } from "@/components/badges"
import { DiffViewer } from "@/components/DiffViewer"
import { Avatar, PriorityIcon, StatusIcon } from "@/components/icons"
import { prLink, PullRequestBlock } from "@/components/pr"
import { ReviewActions } from "@/components/ReviewActions"
import { TaskComments } from "@/components/TaskComments"
import { REVIEW_EVENT_TEXT } from "@/lib/review"
import { Button } from "@/components/ui/button"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Skeleton } from "@/components/ui/skeleton"
import { useTask, useTaskAction } from "@/lib/queries"
import { ago, duration } from "@/lib/time"
import { STATUS_TITLES } from "@/lib/board"
import type { Attempt, TaskDetail } from "@/lib/types"

// The Markdown renderer is the heaviest dependency; load it only when a task
// is opened.
const Markdown = lazy(() => import("@/components/Markdown").then((m) => ({ default: m.Markdown })))

export function TaskSheet({
  owner,
  project,
  number,
  readOnly = false,
  onClose,
}: {
  owner: string
  project: string
  number?: number
  readOnly?: boolean
  onClose: () => void
}) {
  const task = useTask(owner, project, number)
  return (
    <Sheet open={number !== undefined} onOpenChange={(open) => !open && onClose()}>
      <SheetContent className="w-full gap-0 overflow-y-auto sm:max-w-2xl">
        {task.data ? (
          <TaskDetailView task={task.data} owner={owner} project={project} readOnly={readOnly} />
        ) : task.error ? (
          <SheetHeader>
            <SheetTitle>Couldn't load #{number}</SheetTitle>
            <SheetDescription>{task.error.message}</SheetDescription>
          </SheetHeader>
        ) : (
          <SheetHeader className="gap-3">
            <SheetTitle className="sr-only">Loading task</SheetTitle>
            <Skeleton className="h-4 w-24" />
            <Skeleton className="h-7 w-3/4" />
            <Skeleton className="mt-4 h-32 w-full" />
          </SheetHeader>
        )}
      </SheetContent>
    </Sheet>
  )
}

function TaskDetailView({ task, owner, project, readOnly }: { task: TaskDetail; owner: string; project: string; readOnly: boolean }) {
  const cancel = useTaskAction(owner, project, "cancel")
  const retry = useTaskAction(owner, project, "retry")
  const canCancel = !readOnly && ["queued", "running", "review"].includes(task.status)
  const canRetry = !readOnly && (task.status === "failed" || task.status === "canceled")
  // The pull request holds the latest successful attempt's changes, so that
  // attempt's diff can point to it when it's too big to show here.
  const prURL = prLink(task.pr)
  const prAttempt = prURL ? task.attempt_log.findLast((a) => a.outcome === "succeeded")?.number : undefined

  return (
    <>
      <SheetHeader className="gap-3 border-b pr-12">
        <div className="flex items-center gap-2">
          <SheetDescription className="text-xs tabular-nums">
            {task.project}#{task.number}
          </SheetDescription>
          <div className="ml-auto flex gap-1.5">
            {canCancel && (
              <ConfirmButton
                label="Cancel"
                confirmLabel="Confirm cancel"
                icon={<XCircle />}
                pending={cancel.isPending}
                onConfirm={() =>
                  cancel.mutate(task.number, {
                    onSuccess: () => toast.success(`Canceled #${task.number}`),
                    onError: (e) => toast.error(e.message),
                  })
                }
              />
            )}
            {canRetry && (
              <Button
                variant="outline"
                size="sm"
                className="h-7"
                disabled={retry.isPending}
                onClick={() =>
                  retry.mutate(task.number, {
                    onSuccess: () => toast.success(`Queued #${task.number} again`),
                    onError: (e) => toast.error(e.message),
                  })
                }
              >
                <RotateCcw /> Retry
              </Button>
            )}
          </div>
        </div>
        <SheetTitle className="text-lg leading-snug font-semibold">{task.title}</SheetTitle>
        <div className="flex flex-wrap items-center gap-1.5">
          <Property>
            <StatusIcon status={task.status} /> {STATUS_TITLES[task.status]}
          </Property>
          <Property>
            <PriorityIcon priority={task.priority} /> <span className="capitalize">{task.priority}</span>
          </Property>
          {task.runner && (
            <Property>
              <Avatar name={task.runner} className="size-4 text-[9px]" /> {task.runner}
            </Property>
          )}
          {task.tags.map((t) => (
            <Tag key={t}>{t}</Tag>
          ))}
        </div>
      </SheetHeader>

      <div className="grid gap-7 px-4 py-5">
        <ReviewActions task={task} owner={owner} project={project} />
        {task.pr && <PullRequestBlock pr={task.pr} />}

        <Section title="Spec">
          {task.spec ? (
            <Suspense fallback={<p className="whitespace-pre-wrap">{task.spec}</p>}>
              <Markdown>{task.spec}</Markdown>
            </Suspense>
          ) : (
            <p className="text-muted-foreground">No spec.</p>
          )}
        </Section>

        {task.attempt_log.length > 0 && (
          <Section title={`Attempts · ${task.attempt_log.length}`}>
            <ol className="grid gap-2">
              {task.attempt_log.map((a) => (
                <AttemptRow key={a.number} attempt={a} fullDiffURL={a.number === prAttempt ? `${prURL}/files` : undefined} />
              ))}
            </ol>
          </Section>
        )}

        <Section title="Activity">
          <ol className="grid gap-2.5 text-[13px]">
            {task.history.map((e, i) => {
              const who = e.runner || e.actor || "jove"
              return (
                <li key={i} className="flex items-center gap-2">
                  <Avatar name={who} className="size-4 text-[9px]" />
                  <span className="min-w-0">
                    <span className="font-medium">{who}</span>{" "}
                    <span className="text-muted-foreground">{describe(e.kind)}</span>
                    <span className="text-muted-foreground"> · {ago(e.at)}</span>
                  </span>
                </li>
              )
            })}
          </ol>
        </Section>

        <TaskComments task={task} owner={owner} project={project} />

        <p className="text-xs text-muted-foreground">
          Created by {task.created_by} {ago(task.created_at)}
        </p>
      </div>
    </>
  )
}

const EVENT_TEXT: Record<string, string> = {
  "task.created": "created the task",
  "task.claimed": "picked it up",
  "task.completed": "finished it",
  "task.failed": "reported a failure",
  "task.released": "handed it back to the queue",
  "task.expired": "stopped responding; it went back to the queue",
  "task.canceled": "canceled it",
  "task.retried": "queued it again",
  ...REVIEW_EVENT_TEXT,
}

function describe(kind: string) {
  return EVENT_TEXT[kind] ?? kind.replace(/^task\./, "")
}

function Property({ children }: { children: React.ReactNode }) {
  return <span className="inline-flex h-6 items-center gap-1.5 rounded-md border px-2 text-xs">{children}</span>
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="grid gap-2.5">
      <h3 className="text-xs font-medium text-muted-foreground">{title}</h3>
      {children}
    </section>
  )
}

function AttemptRow({ attempt: a, fullDiffURL }: { attempt: Attempt; fullDiffURL?: string }) {
  const [now, setNow] = useState(() => new Date().toISOString())
  useEffect(() => {
    if (a.ended_at) return
    const t = setInterval(() => setNow(new Date().toISOString()), 1000)
    return () => clearInterval(t)
  }, [a.ended_at])
  return (
    <li className="grid gap-2 rounded-md border px-3 py-2.5">
      <div className="flex flex-wrap items-center gap-2 text-[13px]">
        <span className="text-muted-foreground tabular-nums">#{a.number}</span>
        <Avatar name={a.runner} className="size-4 text-[9px]" />
        <span className="font-medium">{a.runner}</span>
        <StatusBadge status={a.outcome} className="h-5 text-[11px]" />
        <span className="ml-auto text-xs text-muted-foreground">
          {ago(a.started_at)} · {a.ended_at ? duration(a.started_at, a.ended_at) : `running ${duration(a.started_at, now)}`}
        </span>
      </div>
      {a.summary && (
        <Suspense fallback={<p className="text-[13px] whitespace-pre-wrap wrap-anywhere">{a.summary}</p>}>
          <Markdown className="min-w-0 text-[13px] wrap-anywhere">{a.summary}</Markdown>
        </Suspense>
      )}
      {a.error && <p className="text-[13px] wrap-anywhere text-muted-foreground">{a.error}</p>}
      {a.pr_url && /^https?:\/\//.test(a.pr_url) && (
        <a
          href={a.pr_url}
          target="_blank"
          rel="noopener noreferrer"
          className="inline-flex w-fit items-center gap-1 text-[13px] underline underline-offset-2"
        >
          Pull request <ExternalLink className="size-3" />
        </a>
      )}
      {a.diff && <DiffViewer diff={a.diff} fullURL={fullDiffURL} />}
    </li>
  )
}

// ConfirmButton asks for a second click before doing something destructive.
function ConfirmButton({
  label,
  confirmLabel,
  icon,
  pending,
  onConfirm,
}: {
  label: string
  confirmLabel: string
  icon: React.ReactNode
  pending: boolean
  onConfirm: () => void
}) {
  const [armed, setArmed] = useState(false)
  useEffect(() => {
    if (!armed) return
    const t = setTimeout(() => setArmed(false), 3000)
    return () => clearTimeout(t)
  }, [armed])
  return (
    <Button
      variant={armed ? "destructive" : "outline"}
      size="sm"
      className="h-7"
      disabled={pending}
      onClick={() => {
        if (armed) {
          setArmed(false)
          onConfirm()
        } else {
          setArmed(true)
        }
      }}
    >
      {icon} {armed ? confirmLabel : label}
    </Button>
  )
}
