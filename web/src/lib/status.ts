// Badge classes per task status and attempt outcome, written out in full so
// Tailwind can see them.

export const statusBadge: Record<string, string> = {
  queued: "bg-queued/15 text-queued",
  running: "bg-running/15 text-running",
  review: "bg-review/15 text-review",
  done: "bg-done/15 text-done",
  succeeded: "bg-done/15 text-done",
  failed: "bg-failed/15 text-failed",
  expired: "bg-failed/15 text-failed",
  canceled: "bg-muted text-muted-foreground",
  released: "bg-muted text-muted-foreground",
}
