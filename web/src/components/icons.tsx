import type { CSSProperties } from "react"
import type { Priority } from "@/lib/types"
import { cn } from "@/lib/utils"

// hashOf turns a handle into a stable number, for picking its colour.
function hashOf(s: string) {
  let hash = 0
  for (const ch of s) hash = (hash * 31 + ch.charCodeAt(0)) >>> 0
  return hash
}

// StatusIcon draws Linear-style state circles: empty while queued, filling up
// as work moves forward, solid with a mark once it's over.
export function StatusIcon({ status, className }: { status: string; className?: string }) {
  const base = cn("size-3.5 shrink-0", className)
  switch (status) {
    case "running":
      return (
        <svg viewBox="0 0 14 14" className={cn(base, "text-running")} aria-label="Running">
          <circle cx="7" cy="7" r="6" fill="none" stroke="currentColor" strokeWidth="1.5" />
          <path d="M7 7V3.5A3.5 3.5 0 0 1 7 10.5Z" fill="currentColor" />
        </svg>
      )
    case "review":
      return (
        <svg viewBox="0 0 14 14" className={cn(base, "text-review")} aria-label="In review">
          <circle cx="7" cy="7" r="6" fill="none" stroke="currentColor" strokeWidth="1.5" />
          <path d="M7 7V3.5A3.5 3.5 0 1 1 3.5 7Z" fill="currentColor" />
        </svg>
      )
    case "done":
    case "succeeded":
      return (
        <svg viewBox="0 0 14 14" className={cn(base, "text-done")} aria-label="Done">
          <circle cx="7" cy="7" r="7" fill="currentColor" />
          <path d="M4.3 7.2 6.2 9l3.5-3.8" fill="none" stroke="white" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      )
    case "failed":
    case "expired":
    case "canceled":
    case "released":
      return (
        <svg
          viewBox="0 0 14 14"
          className={cn(base, status === "failed" || status === "expired" ? "text-failed" : "text-muted-foreground")}
          aria-label={status}
        >
          <circle cx="7" cy="7" r="7" fill="currentColor" />
          <path d="m4.8 4.8 4.4 4.4m0-4.4L4.8 9.2" stroke="white" strokeWidth="1.5" strokeLinecap="round" />
        </svg>
      )
    default:
      return (
        <svg viewBox="0 0 14 14" className={cn(base, "text-queued")} aria-label="Queued">
          <circle cx="7" cy="7" r="6" fill="none" stroke="currentColor" strokeWidth="1.5" />
        </svg>
      )
  }
}

// PriorityIcon is a three-bar signal: one bar for low, three for high.
export function PriorityIcon({ priority, className }: { priority: Priority; className?: string }) {
  const level = priority === "high" ? 3 : priority === "normal" ? 2 : 1
  return (
    <svg
      viewBox="0 0 14 14"
      className={cn("size-3.5 shrink-0", priority === "high" ? "text-high" : "text-muted-foreground", className)}
      aria-label={`${priority} priority`}
    >
      {[0, 1, 2].map((i) => {
        const h = 3.5 + i * 3.5
        return <rect key={i} x={1 + i * 4.25} y={12.5 - h} width="3.25" height={h} rx="0.8" fill="currentColor" opacity={i < level ? 1 : 0.25} />
      })}
    </svg>
  )
}

const AVATAR_COLORS = [
  "bg-rose-500", "bg-orange-500", "bg-amber-500", "bg-lime-600", "bg-emerald-500",
  "bg-teal-500", "bg-sky-500", "bg-indigo-500", "bg-violet-500", "bg-fuchsia-500",
]

// Avatar shows a person's initial in a colour derived from their handle, so
// "aisha/macbook" and "aisha/desktop" share a colour.
// PersonAvatar is someone's GitHub picture, or their initial if they have none.
export function PersonAvatar({ person, className = "size-8" }: { person: { handle: string; avatar_url?: string }; className?: string }) {
  return person.avatar_url ? (
    <img src={person.avatar_url} alt="" title={person.handle} className={cn("shrink-0 rounded-full bg-muted", className)} />
  ) : (
    <Avatar name={person.handle} className={className} />
  )
}

export function Avatar({ name, className }: { name: string; className?: string }) {
  const person = name.split("/")[0]
  const hash = hashOf(person)
  return (
    <span
      title={name}
      className={cn(
        "inline-flex size-5 shrink-0 items-center justify-center rounded-full text-[10px] font-semibold text-white uppercase",
        AVATAR_COLORS[hash % AVATAR_COLORS.length],
        className,
      )}
    >
      {person[0]}
    </span>
  )
}

// The hues a group's mark can take. Its handle picks one, so a group keeps
// its colour everywhere with nothing to set. The tint is .group-mark in
// index.css.
const GROUP_HUES = [262, 200, 152, 28, 340, 48, 290, 176]

// GroupMark is a group's initial on a tile tinted in the group's colour.
export function GroupMark({ handle, className }: { handle: string; className?: string }) {
  return (
    <span
      className={cn("group-mark flex size-5 shrink-0 items-center justify-center rounded-[5px] text-[10px] font-bold uppercase", className)}
      style={{ "--mark-hue": GROUP_HUES[hashOf(handle) % GROUP_HUES.length] } as CSSProperties}
    >
      {handle[0]}
    </span>
  )
}
