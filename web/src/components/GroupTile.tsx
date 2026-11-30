import { ChevronRight, Globe, Lock } from "lucide-react"
import type { ReactNode } from "react"
import { Link } from "react-router"
import { GroupMark } from "@/components/icons"
import { Skeleton } from "@/components/ui/skeleton"

// GroupTile is how a group appears as a card, on Home and in Explore.
export function GroupTile({
  handle,
  name,
  visibility,
  subtitle,
  description,
  stats,
}: {
  handle: string
  name?: string
  visibility: "public" | "private"
  subtitle?: string
  description?: string
  stats: { label: string; value?: ReactNode; live?: boolean }[]
}) {
  return (
    <Link to={`/${handle}`} className="group/card flex flex-col rounded-lg border bg-card p-4 transition-colors hover:border-foreground/15">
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
      {description !== undefined && (
        <p className="mt-3 line-clamp-2 min-h-[2.6em] text-[13px] text-muted-foreground">{description || "No description yet."}</p>
      )}
      <dl className="mt-4 grid gap-2" style={{ gridTemplateColumns: `repeat(${stats.length}, minmax(0, 1fr))` }}>
        {stats.map((s) => (
          <div key={s.label} className="min-w-0">
            <dd className="flex items-center gap-1.5 text-lg font-semibold tabular-nums">
              {s.value === undefined ? <Skeleton className="h-6 w-8" /> : s.value}
              {s.live && <span className="size-1.5 rounded-full bg-review" />}
            </dd>
            <dt className="truncate text-xs text-muted-foreground">{s.label}</dt>
          </div>
        ))}
      </dl>
    </Link>
  )
}
