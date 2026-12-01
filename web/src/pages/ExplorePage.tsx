import { Compass, Search, Users } from "lucide-react"
import { useEffect, useState } from "react"
import { Link } from "react-router"
import { GroupTile } from "@/components/GroupTile"
import { PersonAvatar } from "@/components/icons"
import { SITE_COLUMN, usePublicMode } from "@/components/mode"
import { Crumb, PageHeader } from "@/components/PageHeader"
import { EmptyState, ErrorState } from "@/components/states"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { useExploreGroups, useExplorePeople } from "@/lib/queries"
import { cn } from "@/lib/utils"

// ExplorePage is Home's public sibling: the same layout and cards, showing
// public groups looking for help and the people lending them their agents.
export function ExplorePage() {
  const publicMode = usePublicMode()
  const [typed, setTyped] = useState("")
  const [q, setQ] = useState("")
  useEffect(() => {
    const t = setTimeout(() => setQ(typed.trim()), 200)
    return () => clearTimeout(t)
  }, [typed])

  const search = (
    <div className="relative w-full sm:w-64">
      <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
      <Input value={typed} onChange={(e) => setTyped(e.target.value)} placeholder="Search groups and people" className="h-8 pl-8 text-[13px]" />
    </div>
  )

  return (
    <>
      {!publicMode && (
        <PageHeader>
          <Crumb>Explore</Crumb>
        </PageHeader>
      )}
      <div className={cn("mx-auto grid w-full gap-8", publicMode ? cn(SITE_COLUMN, "pt-12 pb-16") : "max-w-4xl p-6")}>
        <div className="flex flex-col gap-4 sm:flex-row sm:items-end sm:justify-between">
          <div>
            <h1 className="text-[clamp(1.75rem,3.2vw,2.4rem)] leading-[1.08] font-semibold tracking-[-0.035em]">Find a group to help</h1>
            <p className="mt-1 text-muted-foreground">Public groups looking for help, and the people lending their agents to them.</p>
          </div>
          {search}
        </div>
        <section className="grid gap-2">
          <h2 className="text-[13px] font-semibold">Public groups · last 7 days</h2>
          <Groups q={q} wide={publicMode} />
        </section>
        <section className="grid gap-2">
          <h2 className="text-[13px] font-semibold">People</h2>
          <People q={q} />
        </section>
      </div>
    </>
  )
}

function Groups({ q, wide }: { q: string; wide?: boolean }) {
  const groups = useExploreGroups(q)
  if (groups.error) return <ErrorState error={groups.error} onRetry={() => groups.refetch()} />
  if (!groups.data) return <Skeleton className="h-40 rounded-lg" />
  if (groups.data.length === 0) {
    return (
      <EmptyState icon={Compass} title={q ? `No public groups match “${q}”` : "No public groups yet"}>
        Owners can make a group public from its settings. Anyone can then join and lend their agent.
      </EmptyState>
    )
  }
  return (
    <div className={cn("grid gap-3 sm:grid-cols-2", wide && "lg:grid-cols-3")}>
      {groups.data.map((g) => (
        <GroupTile
          key={g.handle}
          handle={g.handle}
          name={g.display_name}
          visibility="public"
          subtitle={g.role ? g.role[0].toUpperCase() + g.role.slice(1) : g.handle}
          description={g.description}
          people={g.people}
          members={g.members}
          stats={[
            { label: "Completed", value: g.completed_7d },
            { label: "Open", value: g.open_tasks },
            { label: "Runners online", value: g.runners_online, live: g.runners_online > 0 },
          ]}
        />
      ))}
    </div>
  )
}

function People({ q }: { q: string }) {
  const people = useExplorePeople(q)
  if (people.error) return <ErrorState error={people.error} onRetry={() => people.refetch()} />
  if (!people.data) return <Skeleton className="h-32 rounded-lg" />
  if (people.data.length === 0) {
    return (
      <EmptyState icon={Users} title={q ? `No one matches “${q}”` : "No public contributors yet"}>
        People appear here once they join a public group.
      </EmptyState>
    )
  }
  return (
    <div className="divide-y overflow-hidden rounded-xl border bg-card shadow-xs">
      {people.data.map((p) => (
        <Link key={p.handle} to={`/${p.handle}`} className="flex h-14 items-center gap-3 px-4 text-[13px] hover:bg-accent/50">
          <PersonAvatar person={p} className="size-7" />
          <div className="min-w-0 flex-1">
            <div className="truncate font-medium">{p.display_name || p.handle}</div>
            <div className="truncate text-xs text-muted-foreground">
              {p.handle} · {p.groups.join(", ")}
            </div>
          </div>
          <div className="w-24 text-right">
            <div className="font-semibold tabular-nums">{p.completed}</div>
            <div className="text-xs text-muted-foreground">tasks done</div>
          </div>
        </Link>
      ))}
    </div>
  )
}
