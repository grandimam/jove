import { FolderGit2, Globe, Lock, LogIn, Settings, UserPlus } from "lucide-react"
import { useEffect, useRef, useState } from "react"
import { Link, useLocation, useParams, useSearchParams } from "react-router"
import { toast } from "sonner"
import { GroupGitHub } from "@/components/github"
import { GroupMark, PersonAvatar } from "@/components/icons"
import { InsightsView } from "@/components/insights/InsightsView"
import { InviteDialog } from "@/components/InviteDialog"
import { MemberMenu } from "@/components/MemberMenu"
import { usePageClass, usePublicMode } from "@/components/mode"
import { NewProjectDialog } from "@/components/NewProjectDialog"
import { Crumb, PageHeader } from "@/components/PageHeader"
import { EmptyState, ErrorState } from "@/components/states"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Skeleton } from "@/components/ui/skeleton"
import { Textarea } from "@/components/ui/textarea"
import { APIError } from "@/lib/api"
import { can, useGroup, useGroupMembers, useGroupMembership, useLinkGitHub, useMe, usePerson, useProjects, useUpdateGroup } from "@/lib/queries"
import type { Group } from "@/lib/types"
import { cn } from "@/lib/utils"
import { NotFoundPage } from "@/pages/NotFoundPage"

// OwnerPage is jove.run/<handle>: a group's overview, or a person's profile
// (users and groups share handles).
export function OwnerPage() {
  const { owner = "" } = useParams()
  const group = useGroup(owner)
  const notAGroup = group.error instanceof APIError && group.error.status === 404
  if (group.isPending) return <Skeleton className="m-6 h-64 rounded-lg" />
  if (notAGroup) return <PersonPage handle={owner} />
  if (group.error) return <ErrorState error={group.error} onRetry={() => group.refetch()} />
  return <GroupPage group={group.data} />
}

function GroupPage({ group }: { group: Group }) {
  const pageClass = usePageClass("mx-auto grid w-full max-w-5xl gap-8 p-6", "grid gap-8 py-8")
  const owner = group.handle
  const me = useMe()
  const publicMode = usePublicMode()
  const projects = useProjects(owner)
  const { join } = useGroupMembership(owner)
  const { pathname } = useLocation()
  const [newProject, setNewProject] = useState(false)
  const [settings, setSettings] = useState(false)
  const [invite, setInvite] = useState(false)
  const name = group.display_name || owner
  useGitHubReturn(group, () => setSettings(true))
  const viewer = group.role === "viewer"
  const roleLabel = group.primary_owner === me.data?.handle ? "Primary owner" : viewer ? null : group.role

  return (
    <>
      <PageHeader
        actions={
          publicMode ? (
            <Button asChild size="sm" className="h-7">
              <a href={`/auth/github/login?return_to=${encodeURIComponent(pathname)}`}>
                <LogIn /> Sign in to join
              </a>
            </Button>
          ) : viewer ? (
            <Button
              size="sm"
              className="h-7"
              disabled={join.isPending}
              onClick={() =>
                join.mutate(undefined, {
                  onSuccess: () => toast.success(`You joined ${name}`, { description: "You can now run its tasks." }),
                  onError: (e) => toast.error(e.message),
                })
              }
            >
              <UserPlus /> Join
            </Button>
          ) : can.manage(group.role) ? (
            <>
              <Button size="sm" variant="ghost" className="h-7 text-muted-foreground" aria-label="Invite" onClick={() => setInvite(true)}>
                <UserPlus /> <span className="hidden sm:inline">Invite</span>
              </Button>
              {group.role === "owner" && (
                <Button size="sm" variant="ghost" className="h-7 text-muted-foreground" aria-label="Settings" onClick={() => setSettings(true)}>
                  <Settings /> <span className="hidden sm:inline">Settings</span>
                </Button>
              )}
            </>
          ) : null
        }
      >
        <GroupMark handle={owner} className="mr-1 size-5 text-[10px]" />
        <span className="truncate font-medium">{name}</span>
        <span className="ml-2 hidden items-center gap-2 text-xs text-muted-foreground sm:inline-flex">
          {roleLabel && (
            <>
              <span className="capitalize">{roleLabel}</span>
              <span aria-hidden="true">·</span>
            </>
          )}
          <span className="inline-flex items-center gap-1 capitalize">
            {group.visibility === "public" ? <Globe className="size-3" /> : <Lock className="size-3" />}
            {group.visibility}
          </span>
          <span aria-hidden="true">·</span>
          <a href="#members" className="hover:text-foreground">
            {group.members} member{group.members === 1 ? "" : "s"}
          </a>
        </span>
      </PageHeader>

      <div className={pageClass}>
        {group.description && <p className="max-w-2xl text-[15px] text-muted-foreground">{group.description}</p>}

        {/* Members see projects in the sidebar; visitors need them here. */}
        {(viewer || publicMode) && projects.data && projects.data.length > 0 && (
          <section className="grid gap-2">
            <h2 className="text-[13px] font-semibold">Projects</h2>
            <div className="flex flex-wrap gap-2">
              {projects.data.map((p) => (
                <Link
                  key={p.name}
                  to={`/${owner}/${p.name}`}
                  className="inline-flex items-center gap-2 rounded-md border bg-card px-3 py-1.5 text-[13px] hover:border-foreground/20"
                >
                  <FolderGit2 className="size-3.5 text-muted-foreground" /> {p.name}
                </Link>
              ))}
            </div>
          </section>
        )}

        {projects.error ? (
          <ErrorState error={projects.error} onRetry={() => projects.refetch()} />
        ) : projects.isPending ? (
          <Skeleton className="h-64 rounded-lg" />
        ) : projects.data.length === 0 ? (
          <EmptyState
            icon={FolderGit2}
            title="No projects yet"
            action={can.manage(group.role) && <Button onClick={() => setNewProject(true)}>Create a project</Button>}
          >
            A project is a repository plus a board of tasks for the group's runners.
          </EmptyState>
        ) : (
          <InsightsView owner={owner} />
        )}

        <Members group={group} />
      </div>

      {can.manage(group.role) && <NewProjectDialog open={newProject} onOpenChange={setNewProject} defaultOwner={owner} />}
      {group.role === "owner" && <GroupSettings group={group} open={settings} onOpenChange={setSettings} />}
      {can.manage(group.role) && <InviteDialog group={group} open={invite} onOpenChange={setInvite} />}
    </>
  )
}

// Members lists everyone in the group, owners first, with what their
// runners finished for it.
function Members({ group }: { group: Group }) {
  const members = useGroupMembers(group.handle)
  const me = useMe()
  const manager = can.manage(group.role)
  const [all, setAll] = useState(false)
  const shown = all ? members.data : members.data?.slice(0, 8)
  return (
    <section id="members" className="grid scroll-mt-16 gap-2">
      <h2 className="text-[13px] font-semibold">
        Members <span className="font-normal text-muted-foreground">· {group.members}</span>
      </h2>
      {members.error ? (
        <ErrorState error={members.error} onRetry={() => members.refetch()} />
      ) : !members.data ? (
        <Skeleton className="h-28 rounded-lg" />
      ) : (
        <div className="divide-y overflow-hidden rounded-lg border bg-card">
          {shown!.map((m) => (
            <div key={m.handle} className="flex h-14 items-center gap-3 px-4 text-[13px] hover:bg-accent/50">
              <Link to={`/${m.handle}`} className="flex min-w-0 flex-1 items-center gap-3">
                <PersonAvatar person={m} className="size-7" />
                <div className="min-w-0 flex-1">
                  <div className="truncate font-medium">{m.display_name || m.handle}</div>
                  <div className="truncate text-xs text-muted-foreground">
                    {m.handle} · {m.handle === group.primary_owner ? "Primary owner" : m.role[0].toUpperCase() + m.role.slice(1)}
                  </div>
                </div>
                <div className="w-24 text-right">
                  <div className="font-semibold tabular-nums">{m.completed}</div>
                  <div className="text-xs text-muted-foreground">tasks done</div>
                </div>
              </Link>
              {manager && <MemberMenu group={group} member={m} me={me.data?.handle} />}
            </div>
          ))}
          {!all && members.data.length > 8 && (
            <button type="button" onClick={() => setAll(true)} className="h-10 w-full text-[13px] text-muted-foreground hover:bg-accent/50 hover:text-foreground">
              Show all {members.data.length}
            </button>
          )}
        </div>
      )}
    </section>
  )
}

// useGitHubReturn handles coming back from GitHub after installing the jove
// app (?settings=github&installation_id=…): link that account to the group
// if it has none yet, and show the settings.
function useGitHubReturn(group: Group, openSettings: () => void) {
  const [params, setParams] = useSearchParams()
  const link = useLinkGitHub(group.handle)
  const done = useRef(false)
  useEffect(() => {
    if (done.current || group.role !== "owner" || params.get("settings") !== "github") return
    done.current = true
    const id = Number(params.get("installation_id"))
    setParams({}, { replace: true })
    if (id && !group.github) {
      link.mutate(id, {
        onSuccess: (g) => toast.success(`Connected to GitHub`, { description: g && `Repositories live in ${g.github?.account}.` }),
        onError: (e) => toast.error(e.message),
        onSettled: openSettings,
      })
    } else {
      openSettings()
    }
  }, [group, params, setParams, link, openSettings])
}

function GroupSettings({ group, open, onOpenChange }: { group: Group; open: boolean; onOpenChange: (o: boolean) => void }) {
  const update = useUpdateGroup(group.handle)
  const [description, setDescription] = useState(group.description ?? "")
  const [visibility, setVisibility] = useState(group.visibility)
  const [queueLimit, setQueueLimit] = useState(group.max_queued_per_requester ? String(group.max_queued_per_requester) : "")
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <form
          className="grid gap-5"
          onSubmit={(e) => {
            e.preventDefault()
            update.mutate(
              { description, visibility, max_queued_per_requester: Number(queueLimit) || 0 },
              { onSuccess: () => (toast.success("Saved"), onOpenChange(false)), onError: (err) => toast.error(err.message) },
            )
          }}
        >
          <DialogHeader>
            <DialogTitle>Group settings</DialogTitle>
            <DialogDescription>{group.display_name || group.handle}</DialogDescription>
          </DialogHeader>
          <div className="grid gap-2">
            <Label htmlFor="group-description">Description</Label>
            <Textarea
              id="group-description"
              rows={3}
              maxLength={280}
              placeholder="What the group is building, and the help it wants"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
          </div>
          <div className="grid gap-2">
            <span className="text-sm font-medium">Who can see it</span>
            <div className="grid gap-2 sm:grid-cols-2">
              {([
                ["private", Lock, "Private", "Only members see it. People join by invite."],
                ["public", Globe, "Public", "Anyone can see the boards and join to run tasks. Only maintainers add tasks."],
              ] as const).map(([value, Icon, title, body]) => (
                <button
                  key={value}
                  type="button"
                  onClick={() => setVisibility(value)}
                  className={cn("rounded-md border p-3 text-left", visibility === value && "border-primary ring-2 ring-primary/20")}
                >
                  <span className="flex items-center gap-1.5 text-[13px] font-medium">
                    <Icon className="size-3.5" /> {title}
                  </span>
                  <span className="mt-1 block text-xs text-muted-foreground">{body}</span>
                </button>
              ))}
            </div>
          </div>
          <div className="grid gap-2">
            <Label htmlFor="group-queue-limit">Queued tasks per person</Label>
            <Input
              id="group-queue-limit"
              type="number"
              min={0}
              inputMode="numeric"
              className="w-32"
              placeholder="No limit"
              value={queueLimit}
              onChange={(e) => setQueueLimit(e.target.value)}
            />
            <span className="text-xs text-muted-foreground">
              The most tasks one person can have waiting in a project at once. Runners already take turns between people; this
              keeps one person's backlog from filling the board.
            </span>
          </div>
          <div className="grid gap-2">
            <span className="text-sm font-medium">Where repositories live</span>
            <GroupGitHub group={group} active={open} />
          </div>
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={update.isPending}>
              Save
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function PersonPage({ handle }: { handle: string }) {
  const pageClass = usePageClass("mx-auto grid w-full max-w-3xl gap-8 p-6", "grid gap-8 py-8")
  const person = usePerson(handle)
  const me = useMe()
  if (person.isPending) return <Skeleton className="m-6 h-48 rounded-lg" />
  if (person.error) return <NotFoundPage />
  const p = person.data
  const isMe = me.data?.handle === handle
  return (
    <>
      <PageHeader>
        <Crumb>{p.display_name || p.handle}</Crumb>
      </PageHeader>
      <div className={pageClass}>
        <div className="flex items-center gap-4">
          <PersonAvatar person={p} className="size-16 text-2xl" />
          <div className="min-w-0">
            <h1 className="truncate text-xl font-semibold tracking-tight">{p.display_name || p.handle}</h1>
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
        </div>
        <dl className="grid grid-cols-2 gap-px overflow-hidden rounded-lg border bg-border sm:grid-cols-3">
          <div className="bg-card px-4 py-3">
            <dt className="text-xs text-muted-foreground">Tasks done in public groups</dt>
            <dd className="mt-1 text-xl font-semibold tabular-nums">{p.completed}</dd>
          </div>
          <div className="bg-card px-4 py-3">
            <dt className="text-xs text-muted-foreground">Public groups</dt>
            <dd className="mt-1 text-xl font-semibold tabular-nums">{p.groups.length}</dd>
          </div>
          <div className="bg-card px-4 py-3">
            <dt className="text-xs text-muted-foreground">On jove since</dt>
            <dd className="mt-1 text-xl font-semibold">{new Date(p.created_at).toLocaleDateString(undefined, { month: "short", year: "numeric" })}</dd>
          </div>
        </dl>
        <section className="grid gap-2">
          <h2 className="text-[13px] font-semibold">Public groups</h2>
          {p.groups.length === 0 ? (
            <p className="text-sm text-muted-foreground">
              {isMe ? "You're not in any public group yet, so your profile is only visible to you." : "None yet."}
            </p>
          ) : (
            <div className="flex flex-wrap gap-2">
              {p.groups.map((g) => (
                <Link key={g} to={`/${g}`} className="inline-flex items-center gap-2 rounded-md border bg-card px-3 py-1.5 text-[13px] hover:border-foreground/20">
                  <GroupMark handle={g} className="size-4 text-[9px]" /> {g}
                </Link>
              ))}
            </div>
          )}
        </section>
      </div>
    </>
  )
}
