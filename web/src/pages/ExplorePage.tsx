import { Compass, Search, Users } from "lucide-react"
import { useEffect, useState } from "react"
import { Link, useSearchParams } from "react-router"
import { Avatar, GroupMark } from "@/components/icons"
import { Crumb, PageHeader } from "@/components/PageHeader"
import { EmptyState, ErrorState } from "@/components/states"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { useExploreGroups, useExplorePeople } from "@/lib/queries"
import type { GroupCard, Person } from "@/lib/types"
import { cn } from "@/lib/utils"

// ExplorePage lists public groups looking for help, and the people who
// contribute to public groups. Open to everyone, signed in or not.
export function ExplorePage() {
  const [params, setParams] = useSearchParams()
  const tab = params.get("tab") === "people" ? "people" : "groups"
  const [typed, setTyped] = useState(params.get("q") ?? "")
  const [q, setQ] = useState(typed)
  useEffect(() => {
    const t = setTimeout(() => setQ(typed.trim()), 200)
    return () => clearTimeout(t)
  }, [typed])

  return (
    <>
      <PageHeader>
        <Crumb>Explore</Crumb>
      </PageHeader>
      <div className="mx-auto grid w-full max-w-5xl gap-6 p-6">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">Explore</h1>
          <p className="text-muted-foreground">Public groups looking for help, and the people lending their agents to them.</p>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <div className="inline-flex rounded-md border p-0.5" role="tablist">
            {(["groups", "people"] as const).map((t) => (
              <button
                key={t}
                role="tab"
                aria-selected={tab === t}
                onClick={() => setParams((p) => (p.set("tab", t), p))}
                className={cn(
                  "rounded px-3 py-1 text-[13px] capitalize text-muted-foreground hover:text-foreground",
                  tab === t && "bg-accent font-medium text-foreground",
                )}
              >
                {t}
              </button>
            ))}
          </div>
          <div className="relative ml-auto w-full sm:w-72">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input value={typed} onChange={(e) => setTyped(e.target.value)} placeholder={`Search ${tab}`} className="h-8 pl-8" />
          </div>
        </div>
        {tab === "groups" ? <Groups q={q} /> : <People q={q} />}
      </div>
    </>
  )
}

function Groups({ q }: { q: string }) {
  const groups = useExploreGroups(q)
  if (groups.error) return <ErrorState error={groups.error} onRetry={() => groups.refetch()} />
  if (!groups.data) return <Grid>{Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-36 rounded-lg" />)}</Grid>
  if (groups.data.length === 0) {
    return (
      <EmptyState icon={Compass} title={q ? `No public groups match “${q}”` : "No public groups yet"}>
        Owners can make a group public from its overview. Anyone can then join and lend their agent.
      </EmptyState>
    )
  }
  return <Grid>{groups.data.map((g) => <GroupTile key={g.handle} group={g} />)}</Grid>
}

function Grid({ children }: { children: React.ReactNode }) {
  return <div className="grid gap-3 sm:grid-cols-2">{children}</div>
}

function GroupTile({ group: g }: { group: GroupCard }) {
  return (
    <Link to={`/${g.handle}`} className="flex flex-col rounded-lg border bg-card p-4 transition-colors hover:border-foreground/15">
      <div className="flex items-center gap-2.5">
        <GroupMark handle={g.handle} className="size-8 rounded-md text-xs" />
        <div className="min-w-0 flex-1">
          <div className="truncate text-[13px] font-medium">{g.display_name || g.handle}</div>
          <div className="truncate text-xs text-muted-foreground">{g.handle}</div>
        </div>
        {g.role && <span className="rounded-full border px-2 py-px text-[11px] text-muted-foreground capitalize">{g.role}</span>}
      </div>
      <p className="mt-3 line-clamp-2 min-h-[2.5em] text-[13px] text-muted-foreground">{g.description || "No description yet."}</p>
      <dl className="mt-4 grid grid-cols-4 gap-2 text-xs">
        <Stat label="members" value={g.members} />
        <Stat label="open tasks" value={g.open_tasks} />
        <Stat label="done · 30d" value={g.completed_30d} />
        <Stat label="runners on" value={g.runners_online} live={g.runners_online > 0} />
      </dl>
    </Link>
  )
}

function Stat({ label, value, live }: { label: string; value: number; live?: boolean }) {
  return (
    <div>
      <dd className="flex items-center gap-1.5 text-[15px] font-semibold tabular-nums">
        {live && <span className="size-1.5 rounded-full bg-review" />}
        {value}
      </dd>
      <dt className="text-muted-foreground">{label}</dt>
    </div>
  )
}

function People({ q }: { q: string }) {
  const people = useExplorePeople(q)
  if (people.error) return <ErrorState error={people.error} onRetry={() => people.refetch()} />
  if (!people.data) return <Skeleton className="h-48 rounded-lg" />
  if (people.data.length === 0) {
    return (
      <EmptyState icon={Users} title={q ? `No one matches “${q}”` : "No public contributors yet"}>
        People appear here once they join a public group.
      </EmptyState>
    )
  }
  return (
    <div className="divide-y overflow-hidden rounded-lg border bg-card">
      {people.data.map((p) => (
        <PersonRow key={p.handle} person={p} />
      ))}
    </div>
  )
}

export function PersonAvatar({ person, className = "size-8" }: { person: Pick<Person, "handle" | "avatar_url">; className?: string }) {
  return person.avatar_url ? (
    <img src={person.avatar_url} alt="" className={cn("shrink-0 rounded-full", className)} />
  ) : (
    <Avatar name={person.handle} className={className} />
  )
}

function PersonRow({ person: p }: { person: Person }) {
  return (
    <Link to={`/${p.handle}`} className="flex items-center gap-3 px-4 py-3 hover:bg-accent/50">
      <PersonAvatar person={p} />
      <div className="min-w-0 flex-1">
        <div className="truncate text-[13px] font-medium">{p.display_name || p.handle}</div>
        <div className="truncate text-xs text-muted-foreground">
          {p.handle} · {p.groups.join(", ")}
        </div>
      </div>
      <div className="text-right">
        <div className="text-[15px] font-semibold tabular-nums">{p.completed}</div>
        <div className="text-xs text-muted-foreground">tasks done</div>
      </div>
    </Link>
  )
}
