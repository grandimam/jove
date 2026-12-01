import { ChevronRight, Globe, Lock } from "lucide-react"
import type { ReactNode } from "react"
import { Link } from "react-router"
import { GroupMark, PersonAvatar } from "@/components/icons"
import { Skeleton } from "@/components/ui/skeleton"

// GroupTile is how a group appears as a card, on Home and in Explore.
export function GroupTile({
  handle,
  name,
  visibility,
  subtitle,
  description,
  people,
  members,
  stats,
}: {
  handle: string
  name?: string
  visibility: "public" | "private"
  subtitle?: string
  description?: string
  people: { handle: string; avatar_url?: string }[]
  members: number
  stats: { label: string; value?: ReactNode; live?: boolean }[]
}) {
  return (
    <Link to={`/${handle}`} className="group/card flex flex-col rounded-xl border bg-card p-4 shadow-xs transition-[border-color,box-shadow,transform] duration-200 hover:-translate-y-px hover:border-foreground/15 hover:shadow-md">
      <div className="flex items-center gap-2.5">
        <GroupMark handle={handle} className="size-7 rounded-md text-xs" />
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-1.5 text-[13px] font-medium">
            <span className="truncate">{name || handle}</span>
            {visibility === "public" ? (
              <Globe className="size-3 shrink-0 text-muted-foreground" />
            ) : (
              <Lock className="size-3 shrink-0 text-muted-foreground" />
            )}
          </div>
          <div className="truncate text-xs text-muted-foreground">{subtitle ?? handle}</div>
        </div>
        <ChevronRight className="size-4 shrink-0 text-muted-foreground transition-transform group-hover/card:translate-x-0.5" />
      </div>
      {description && <p className="mt-3 line-clamp-2 text-[13px] text-muted-foreground">{description}</p>}
      <dl className="mt-4 grid gap-2" style={{ gridTemplateColumns: `repeat(${stats.length}, minmax(0, 1fr))` }}>
        {stats.map((s) => (
          <div key={s.label} className="min-w-0">
            <dd className="flex items-center gap-1.5 text-xl font-semibold tracking-[-0.02em] tabular-nums">
              {s.value === undefined ? <Skeleton className="h-6 w-8" /> : s.value}
              {s.live && <span className="size-1.5 rounded-full bg-review" />}
            </dd>
            <dt className="truncate text-xs text-muted-foreground">{s.label}</dt>
          </div>
        ))}
      </dl>
      <div className="mt-4 flex items-center gap-2 border-t pt-3">
        <div className="flex -space-x-1.5">
          {people.map((p) => (
            <PersonAvatar key={p.handle} person={p} className="size-5 text-[9px] ring-2 ring-card" />
          ))}
        </div>
        <span className="truncate text-xs text-muted-foreground">
          {people.length > 0 && people.slice(0, 2).map((p) => p.handle).join(", ")}
          {members > Math.min(2, people.length) && ` and ${members - Math.min(2, people.length)} more`}
          {members === 0 && "No members yet"}
        </span>
      </div>
    </Link>
  )
}
