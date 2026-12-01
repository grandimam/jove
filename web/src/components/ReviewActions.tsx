import { Check, ExternalLink, GitMerge, Undo2 } from "lucide-react"
import { useState } from "react"
import { toast } from "sonner"
import { CommentForm } from "@/components/CommentForm"
import { StatusIcon } from "@/components/icons"
import { prLink } from "@/components/pr"
import { Button } from "@/components/ui/button"
import { openPR, useApprove, useRequestChanges } from "@/lib/review"
import type { TaskDetail } from "@/lib/types"

// ReviewActions lets a reviewer finish a task in review: approve it, or send
// it back to the queue with feedback for the next attempt. When the task has
// an open pull request, merging it on GitHub is what marks the task done.
export function ReviewActions({ task, owner, project }: { task: TaskDetail; owner: string; project: string }) {
  const [requesting, setRequesting] = useState(false)
  const approve = useApprove(owner, project, task.number)
  const requestChanges = useRequestChanges(owner, project, task.number)
  if (task.status !== "review" || !task.can?.review) return null
  const pr = openPR(task)
  const url = prLink(pr)

  return (
    <section className="grid gap-3 rounded-lg border bg-muted/40 p-3" aria-label="Review">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2.5">
        <div className="flex min-w-0 flex-1 items-start gap-2">
          <StatusIcon status="review" className="mt-[3px]" />
          <div className="grid min-w-0 gap-0.5">
            <span className="text-[13px] font-medium">Ready for review</span>
            <span className="text-xs text-muted-foreground">
              {pr
                ? "Merge it on GitHub to finish, or send it back with feedback."
                : "Approve to mark it done, or send it back with feedback."}
            </span>
          </div>
        </div>
        {!requesting && (
          <div className="flex gap-1.5">
            <Button variant="outline" size="sm" className="h-7" onClick={() => setRequesting(true)}>
              <Undo2 /> Request changes
            </Button>
            {pr ? (
              url ? (
                <Button asChild size="sm" className="h-7">
                  <a href={url} target="_blank" rel="noopener noreferrer">
                    <GitMerge /> Merge the PR on GitHub <ExternalLink className="size-3 opacity-70" />
                  </a>
                </Button>
              ) : (
                <Button size="sm" className="h-7" disabled title="jove is still opening the pull request">
                  <GitMerge /> Merge the PR on GitHub
                </Button>
              )
            ) : (
              <Button
                size="sm"
                className="h-7"
                disabled={approve.isPending}
                onClick={() =>
                  approve.mutate(undefined, {
                    onSuccess: () => toast.success(`Approved #${task.number}`, { description: "It's done." }),
                    onError: (e) => toast.error(e.message),
                  })
                }
              >
                <Check /> Approve
              </Button>
            )}
          </div>
        )}
      </div>
      {requesting && (
        <div className="grid gap-1.5">
          <CommentForm
            autoFocus
            placeholder="What should change? The next attempt's agent reads this."
            submitLabel="Request changes"
            pending={requestChanges.isPending}
            onCancel={() => setRequesting(false)}
            onSubmit={(body, reset) =>
              requestChanges.mutate(body, {
                onSuccess: () => {
                  reset()
                  setRequesting(false)
                  toast.success(`Sent #${task.number} back to the queue`, { description: "The next attempt gets your feedback." })
                },
                onError: (e) => toast.error(e.message),
              })
            }
          />
          {pr && (
            <p className="text-xs text-muted-foreground">The open pull request will be closed; the next attempt opens a new one.</p>
          )}
        </div>
      )}
    </section>
  )
}
