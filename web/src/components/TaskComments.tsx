import { Pencil, Trash2 } from "lucide-react"
import { lazy, Suspense, useEffect, useState } from "react"
import { toast } from "sonner"
import { CommentForm } from "@/components/CommentForm"
import { PersonAvatar } from "@/components/icons"
import { Button } from "@/components/ui/button"
import { useMe } from "@/lib/queries"
import { commentRights, useAddComment, useDeleteComment, useEditComment } from "@/lib/review"
import { ago } from "@/lib/time"
import type { TaskComment, TaskDetail } from "@/lib/types"
import { cn } from "@/lib/utils"

const Markdown = lazy(() => import("@/components/Markdown").then((m) => ({ default: m.Markdown })))

// TaskComments is a task's discussion: the thread, and a composer for those
// who may comment. Everyone who can see the task can read it.
export function TaskComments({ task, owner, project }: { task: TaskDetail; owner: string; project: string }) {
  const me = useMe().data?.handle
  const comments = task.comments ?? []
  const add = useAddComment(owner, project, task.number)

  return (
    <section className="grid gap-3">
      <h3 className="text-xs font-medium text-muted-foreground">
        Comments{comments.length > 0 && ` · ${comments.length}`}
      </h3>
      {comments.length > 0 ? (
        <ol className="grid gap-4">
          {comments.map((c) => (
            <CommentItem key={c.id} comment={c} task={task} owner={owner} project={project} me={me} />
          ))}
        </ol>
      ) : (
        !task.can?.comment && <p className="text-[13px] text-muted-foreground">No comments yet.</p>
      )}
      {task.can?.comment && (
        <CommentForm
          placeholder="Leave a comment…"
          submitLabel="Comment"
          pending={add.isPending}
          onSubmit={(body, reset) => add.mutate(body, { onSuccess: reset, onError: (e) => toast.error(e.message) })}
        />
      )}
    </section>
  )
}

function CommentItem({
  comment: c,
  task,
  owner,
  project,
  me,
}: {
  comment: TaskComment
  task: TaskDetail
  owner: string
  project: string
  me?: string
}) {
  const rights = commentRights(c, task, me)
  const [editing, setEditing] = useState(false)
  const edit = useEditComment(owner, project, task.number)
  const del = useDeleteComment(owner, project, task.number)
  const changeRequest = c.kind === "change_request"

  return (
    <li className="group/comment flex gap-2.5">
      <PersonAvatar person={{ handle: c.author, avatar_url: c.author_avatar_url }} className="mt-px size-5 text-[10px]" />
      <div className="grid min-w-0 flex-1 gap-1">
        <div className="flex min-h-5 flex-wrap items-center gap-x-1.5 text-[13px]">
          <span className="font-medium">{c.author}</span>
          {changeRequest && (
            <span className="inline-flex h-[18px] items-center rounded bg-high/15 px-1.5 text-[11px] font-medium text-high">
              Requested changes{c.attempt ? ` · attempt #${c.attempt}` : ""}
            </span>
          )}
          <span className="text-muted-foreground" title={new Date(c.created_at).toLocaleString()}>
            {ago(c.created_at)}
          </span>
          {c.edited_at && (
            <span className="text-muted-foreground" title={`Edited ${new Date(c.edited_at).toLocaleString()}`}>
              · edited
            </span>
          )}
          {!editing && (rights.edit || rights.delete) && (
            <div className="ml-auto flex items-center gap-0.5 pointer-fine:opacity-0 pointer-fine:group-hover/comment:opacity-100 pointer-fine:focus-within:opacity-100">
              {rights.edit && (
                <Button variant="ghost" size="icon-xs" aria-label="Edit comment" title="Edit" onClick={() => setEditing(true)}>
                  <Pencil />
                </Button>
              )}
              {rights.delete && (
                <DeleteButton
                  pending={del.isPending}
                  onConfirm={() =>
                    del.mutate(c.id, {
                      onSuccess: () => toast.success("Comment deleted"),
                      onError: (e) => toast.error(e.message),
                    })
                  }
                />
              )}
            </div>
          )}
        </div>
        {editing ? (
          <CommentForm
            initial={c.body}
            autoFocus
            placeholder="Say something…"
            submitLabel="Save"
            pending={edit.isPending}
            onCancel={() => setEditing(false)}
            onSubmit={(body) =>
              edit.mutate({ id: c.id, body }, { onSuccess: () => setEditing(false), onError: (e) => toast.error(e.message) })
            }
          />
        ) : (
          <Suspense fallback={<p className="text-[13px] whitespace-pre-wrap">{c.body}</p>}>
            <Markdown className={cn("text-[13px] break-words", changeRequest && "border-l-2 border-high/50 pl-2.5")}>{c.body}</Markdown>
          </Suspense>
        )}
      </div>
    </li>
  )
}

// DeleteButton asks for a second click before deleting.
function DeleteButton({ pending, onConfirm }: { pending: boolean; onConfirm: () => void }) {
  const [armed, setArmed] = useState(false)
  useEffect(() => {
    if (!armed) return
    const t = setTimeout(() => setArmed(false), 3000)
    return () => clearTimeout(t)
  }, [armed])
  return armed ? (
    <Button
      variant="destructive"
      size="xs"
      className="opacity-100"
      disabled={pending}
      onClick={() => {
        setArmed(false)
        onConfirm()
      }}
    >
      Delete?
    </Button>
  ) : (
    <Button variant="ghost" size="icon-xs" aria-label="Delete comment" title="Delete" onClick={() => setArmed(true)}>
      <Trash2 />
    </Button>
  )
}
