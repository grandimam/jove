import { CheckCircle2, FolderGit2, Lock } from "lucide-react"
import type { ReactNode } from "react"
import { Link } from "react-router"
import { GroupMark, PersonAvatar } from "@/components/icons"
import { usePageClass } from "@/components/mode"
import { Crumb, PageHeader } from "@/components/PageHeader"
import { PRIndicator } from "@/components/pr"
import { Skeleton } from "@/components/ui/skeleton"
import { useMe, usePerson } from "@/lib/queries"
import { ago } from "@/lib/time"
import type { Profile } from "@/lib/types"
import { NotFoundPage } from "@/pages/NotFoundPage"

const AGENTS: Record<string, string> = { claude: "Claude Code", codex: "Codex", opencode: "opencode", fake: "Fake agent" }

// PersonPage is jove.run/<handle> for a person: who they are and the work
// their runners did that you can see. Private groups and their work show
// only to the group's members; projects under their own handle only to them.
export function PersonPage({ handle }: { handle: string }) {
  const person = usePerson(handle)
  const me = useMe()
  const pageClass = usePageClass("mx-auto grid w-full max-w-3xl gap-8 p-6", "grid gap-8 py-8")
  if (person.isPending) return <Skeleton className="m-6 h-48 rounded-lg" />
  if (person.error) return <NotFoundPage />
  const p = person.data
  const pr: Profile = p.profile ?? { completed: p.completed, prs_merged: 0, agents: [], groups: [], projects: [], recent: [] }
  const isMe = me.data?.handle === handle
  const hasPrivate = pr.groups.some((g) => g.visibility === "private") || pr.projects.some((x) => x.visibility !== "public")

  return (
    <>
      <PageHeader>
        <Crumb>{p.display_name || p.handle}</Crumb>
      </PageHeader>
      <div className={pageClass}>
        <div className="flex items-center gap-4">
          <PersonAvatar person={p} className="size-16 text-2xl" />
          <div className="min-w-0 flex-1">
            <h1 className="truncate text-[clamp(1.5rem,2.6vw,2rem)] leading-tight font-semibold tracking-[-0.03em]">{p.display_name || p.handle}</h1>
            <div className="text-muted-foreground">
              {p.handle}
              {p.github_login && (
                <>
                  {" · "}
                  <a href={`https://github.com/${p.github_login}`} className="hover:text-foreground">
                    github.com/{p.github_login}
                  </a>
                </>
              )}
            </div>
          </div>
          <div className="hidden text-right text-xs text-muted-foreground sm:block">
            On jove since
            <div className="text-[13px] text-foreground">
              {new Date(p.created_at).toLocaleDateString(undefined, { month: "short", year: "numeric" })}
            </div>
          </div>
        </div>

        <dl className="grid grid-cols-2 gap-px overflow-hidden rounded-xl border bg-border shadow-xs sm:grid-cols-4">
          <Stat label="Tasks done">{pr.completed}</Stat>
          <Stat label="Pull requests merged">{pr.prs_merged}</Stat>
          <Stat label={pr.groups.length === 1 ? "Group" : "Groups"}>{pr.groups.length}</Stat>
          <Stat label="Agents">
            <span className="text-[15px]">{pr.agents.length ? pr.agents.map((a) => AGENTS[a] ?? a).join(", ") : "—"}</span>
          </Stat>
        </dl>

        <Section title="Projects">
          {pr.projects.length === 0 ? (
            <Empty>{isMe ? "Work your runners finish shows up here." : "No work you can see yet."}</Empty>
          ) : (
            <div className="divide-y overflow-hidden rounded-xl border bg-card shadow-xs">
              {pr.projects.map((x) => (
                <Link key={x.project} to={`/${x.project}`} className="flex h-12 items-center gap-3 px-4 text-[13px] hover:bg-accent/50">
                  <FolderGit2 className="size-4 shrink-0 text-muted-foreground" />
                  <span className="min-w-0 flex-1 truncate font-medium">{x.project}</span>
                  {x.visibility !== "public" && <PrivateMark personal={x.visibility === "personal"} />}
                  <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
                    {x.completed} done · {ago(x.last_at)}
                  </span>
                </Link>
              ))}
            </div>
          )}
        </Section>

        {pr.recent.length > 0 && (
          <Section title="Recent work">
            <div className="divide-y overflow-hidden rounded-xl border bg-card shadow-xs">
              {pr.recent.map((w) => (
                <Link
                  key={`${w.project}#${w.number}`}
                  to={`/${w.project}?task=${w.number}`}
                  className="flex h-12 items-center gap-3 px-4 text-[13px] hover:bg-accent/50"
                >
                  <CheckCircle2 className="size-4 shrink-0 text-done" />
                  <span className="shrink-0 text-muted-foreground tabular-nums">
                    {w.project.split("/")[1]}#{w.number}
                  </span>
                  <span className="min-w-0 flex-1 truncate">{w.title}</span>
                  {w.pr && <PRIndicator pr={w.pr} />}
                  <span className="w-16 shrink-0 text-right text-xs text-muted-foreground">{ago(w.at)}</span>
                </Link>
              ))}
            </div>
          </Section>
        )}

        <Section title="Groups">
          {pr.groups.length === 0 ? (
            <Empty>{isMe ? "You're not in a group yet." : "None you can see."}</Empty>
          ) : (
            <div className="flex flex-wrap gap-2">
              {pr.groups.map((g) => (
                <Link
                  key={g.handle}
                  to={`/${g.handle}`}
                  className="inline-flex items-center gap-2 rounded-md border bg-card px-3 py-1.5 text-[13px] hover:border-foreground/20"
                >
                  <GroupMark handle={g.handle} className="size-4 text-[9px]" /> {g.display_name || g.handle}
                  <span className="text-xs text-muted-foreground capitalize">{g.role}</span>
                  {g.visibility === "private" && <Lock className="size-3 text-muted-foreground" />}
                </Link>
              ))}
            </div>
          )}
        </Section>

        {hasPrivate && (
          <p className="text-xs text-muted-foreground">
            <Lock className="mr-1 inline size-3 align-[-2px]" />
            {isMe
              ? "Private groups and your own projects are visible only to you and the groups' members. Visitors see public groups."
              : "You see private groups because you're in them. Other visitors don't."}
          </p>
        )}
      </div>
    </>
  )
}

function Stat({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="min-w-0 bg-card px-4 py-3">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="mt-1 truncate text-2xl font-semibold tracking-[-0.02em] tabular-nums">{children}</dd>
    </div>
  )
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="grid gap-2">
      <h2 className="text-[13px] font-semibold">{title}</h2>
      {children}
    </section>
  )
}

function Empty({ children }: { children: ReactNode }) {
  return <p className="text-sm text-muted-foreground">{children}</p>
}

function PrivateMark({ personal }: { personal: boolean }) {
  return (
    <span className="inline-flex shrink-0 items-center gap-1 text-xs text-muted-foreground">
      <Lock className="size-3" /> {personal ? "Yours" : "Private"}
    </span>
  )
}
