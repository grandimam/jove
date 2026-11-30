import { Compass, Search, Users } from "lucide-react"
import { useEffect, useState } from "react"
import { Link, useMatch } from "react-router"
import { GroupTile } from "@/components/GroupTile"
import { Avatar } from "@/components/icons"
import { Crumb, PageHeader } from "@/components/PageHeader"
import { EmptyState, ErrorState } from "@/components/states"
import { TabBar } from "@/components/TabBar"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { useExploreGroups, useExplorePeople } from "@/lib/queries"
import type { Person } from "@/lib/types"
import { cn } from "@/lib/utils"

// ExplorePage lists public groups looking for help, and the people who
// contribute to public groups. Open to everyone, signed in or not.
export function ExplorePage() {
  const people = useMatch("/explore/people") !== null
  const [typed, setTyped] = useState("")
  const [q, setQ] = useState("")
  useEffect(() => {
    const t = setTimeout(() => setQ(typed.trim()), 200)
    return () => clearTimeout(t)
  }, [typed])

  return (
    <>
      <PageHeader>
        <Crumb>Explore</Crumb>
      </PageHeader>
      <TabBar
        tabs={[
          { to: "/explore", label: "Groups", end: true },
          { to: "/explore/people", label: "People" },
        ]}
      >
        <div className="relative w-44 sm:w-60">
          <Search className="pointer-events-none absolute top-1/2 left-2 size-3.5 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            placeholder={people ? "Search people" : "Search groups"}
            className="h-7 pl-7 text-[13px]"
          />
        </div>
      </TabBar>
      <div className="mx-auto grid w-full max-w-5xl gap-4 p-6">
        <p className="text-muted-foreground">
          {people
            ? "People lending their agents to public groups."
            : "Public groups looking for help. Join one to run its tasks with your own agent."}
        </p>
        {people ? <People q={q} /> : <Groups q={q} />}
      </div>
    </>
  )
}

function Groups({ q }: { q: string }) {
  const groups = useExploreGroups(q)
  if (groups.error) return <ErrorState error={groups.error} onRetry={() => groups.refetch()} />
  if (!groups.data) {
    return (
      <div className="grid gap-3 sm:grid-cols-2">
        {Array.from({ length: 4 }, (_, i) => (
          <Skeleton key={i} className="h-40 rounded-lg" />
        ))}
      </div>
    )
  }
  if (groups.data.length === 0) {
    return (
      <EmptyState icon={Compass} title={q ? `No public groups match “${q}”` : "No public groups yet"}>
        Owners can make a group public from its overview. Anyone can then join and lend their agent.
      </EmptyState>
    )
  }
  return (
    <div className="grid gap-3 sm:grid-cols-2">
      {groups.data.map((g) => (
        <GroupTile
          key={g.handle}
          handle={g.handle}
          name={g.display_name}
          visibility="public"
          subtitle={g.role ? `${g.role[0].toUpperCase() + g.role.slice(1)} · ${g.handle}` : g.handle}
          description={g.description ?? ""}
          stats={[
            { label: "Members", value: g.members },
            { label: "Open tasks", value: g.open_tasks },
            { label: "Done · 30d", value: g.completed_30d },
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

export function PersonAvatar({ person, className = "size-8" }: { person: Pick<Person, "handle" | "avatar_url">; className?: string }) {
  return person.avatar_url ? (
    <img src={person.avatar_url} alt="" className={cn("shrink-0 rounded-full", className)} />
  ) : (
    <Avatar name={person.handle} className={className} />
  )
}
