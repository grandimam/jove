import { describe, expect, it } from "vitest"
import { commentRights, openPR, REVIEW_EVENT_TEXT } from "./review"
import type { Task, TaskAbilities, TaskComment } from "./types"

const task = (pr?: { state: string; url?: string }): Task =>
  ({
    project: "g/p", number: 1, title: "t", tags: [], priority: "normal", status: "review",
    created_by: "dev", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", attempts: 1, pr,
  }) as Task

const comment = (author: string): TaskComment => ({
  id: 1, author, kind: "comment", body: "hi", created_at: "2026-12-01T00:00:00Z",
})

const can = (over: Partial<TaskAbilities> = {}) => ({ can: { comment: false, review: false, moderate: false, ...over } })

describe("openPR", () => {
  it("counts a pull request as open while it's being opened or is open", () => {
    expect(openPR(task())).toBeUndefined()
    expect(openPR(task({ state: "opening" }))).toEqual({ state: "opening" })
    expect(openPR(task({ state: "open", url: "https://github.com/x/y/pull/7" }))?.url).toBe("https://github.com/x/y/pull/7")
    for (const state of ["merged", "closed", "failed"]) expect(openPR(task({ state }))).toBeUndefined()
  })
})

describe("commentRights", () => {
  it("lets authors edit while they can comment, and delete always", () => {
    expect(commentRights(comment("ben"), can({ comment: true }), "ben")).toEqual({ edit: true, delete: true })
    expect(commentRights(comment("ben"), can(), "ben")).toEqual({ edit: false, delete: true })
  })

  it("lets moderators delete anyone's comment, but not edit it", () => {
    expect(commentRights(comment("ben"), can({ comment: true, moderate: true }), "aisha")).toEqual({ edit: false, delete: true })
    expect(commentRights(comment("ben"), can({ comment: true, review: true }), "aisha")).toEqual({ edit: false, delete: false })
  })

  it("gives signed-out visitors nothing", () => {
    expect(commentRights(comment("ben"), can(), undefined)).toEqual({ edit: false, delete: false })
  })
})

describe("REVIEW_EVENT_TEXT", () => {
  it("describes every review event the server records", () => {
    for (const kind of ["task.commented", "task.comment_deleted", "task.approved", "task.changes_requested", "task.pr_superseded"]) {
      expect(REVIEW_EVENT_TEXT[kind]).toBeTruthy()
    }
  })
})
