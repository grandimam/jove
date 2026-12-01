import { useMutation, useQueryClient } from "@tanstack/react-query"
import { request } from "./api"
import { keys } from "./queries"
import type { Task, TaskComment, TaskDetail } from "./types"

// Review: comments on a task, approving it, and requesting changes.

export const MAX_COMMENT_LEN = 10000 // characters; mirrors api.MaxCommentLen

const taskPath = (owner: string, project: string, n: number) =>
  `/v1/projects/${encodeURIComponent(owner)}/${encodeURIComponent(project)}/tasks/${n}`

export const reviewApi = {
  addComment: (owner: string, project: string, n: number, body: string) =>
    request<TaskComment>("POST", `${taskPath(owner, project, n)}/comments`, { body }),
  editComment: (owner: string, project: string, n: number, id: number, body: string) =>
    request<TaskComment>("PATCH", `${taskPath(owner, project, n)}/comments/${id}`, { body }),
  deleteComment: (owner: string, project: string, n: number, id: number) =>
    request<void>("DELETE", `${taskPath(owner, project, n)}/comments/${id}`),
  approve: (owner: string, project: string, n: number) => request<Task>("POST", `${taskPath(owner, project, n)}/approve`),
  requestChanges: (owner: string, project: string, n: number, body: string) =>
    request<Task>("POST", `${taskPath(owner, project, n)}/request-changes`, { body }),
}

// What the activity list says about review events.
export const REVIEW_EVENT_TEXT: Record<string, string> = {
  "task.commented": "commented",
  "task.comment_deleted": "deleted a comment",
  "task.approved": "approved it",
  "task.changes_requested": "requested changes; it went back to the queue",
  "task.pr_superseded": "set aside the open pull request",
}

type OpenPR = { url?: string; number?: number }

// openPR returns the task's pull request while it's open or being opened.
// Merging it on GitHub, not approving here, is what marks the task done.
export function openPR(task: Task): OpenPR | undefined {
  const pr = (task as Task & { pr?: OpenPR & { state: string } }).pr
  return pr && (pr.state === "opening" || pr.state === "open") ? pr : undefined
}

// commentRights says what the viewer may do with one comment, mirroring the
// server: authors edit while they can still comment and always delete;
// owners and maintainers delete anyone's.
export function commentRights(c: TaskComment, task: Pick<TaskDetail, "can">, me: string | undefined) {
  const mine = me !== undefined && c.author === me
  return { edit: mine && task.can.comment, delete: mine || task.can.moderate }
}

function useRefresh(owner: string, project: string, n: number) {
  const qc = useQueryClient()
  return () => {
    qc.invalidateQueries({ queryKey: keys.task(owner, project, n) })
    qc.invalidateQueries({ queryKey: keys.tasks(owner, project) })
  }
}

export function useAddComment(owner: string, project: string, n: number) {
  const onSuccess = useRefresh(owner, project, n)
  return useMutation({ mutationFn: (body: string) => reviewApi.addComment(owner, project, n, body), onSuccess })
}

export function useEditComment(owner: string, project: string, n: number) {
  const onSuccess = useRefresh(owner, project, n)
  return useMutation({
    mutationFn: (v: { id: number; body: string }) => reviewApi.editComment(owner, project, n, v.id, v.body),
    onSuccess,
  })
}

export function useDeleteComment(owner: string, project: string, n: number) {
  const onSuccess = useRefresh(owner, project, n)
  return useMutation({ mutationFn: (id: number) => reviewApi.deleteComment(owner, project, n, id), onSuccess })
}

export function useApprove(owner: string, project: string, n: number) {
  const onSuccess = useRefresh(owner, project, n)
  return useMutation({ mutationFn: () => reviewApi.approve(owner, project, n), onSuccess })
}

export function useRequestChanges(owner: string, project: string, n: number) {
  const onSuccess = useRefresh(owner, project, n)
  return useMutation({ mutationFn: (body: string) => reviewApi.requestChanges(owner, project, n, body), onSuccess })
}
