import { FolderGit2, Globe, Lock, LogIn, Settings, UserPlus } from "lucide-react"
import { useState } from "react"
import { Link, useLocation, useParams } from "react-router"
import { toast } from "sonner"
import { GroupMark } from "@/components/icons"
import { InsightsView } from "@/components/insights/InsightsView"
import { usePublicMode } from "@/components/mode"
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
import { Label } from "@/components/ui/label"
import { Skeleton } from "@/components/ui/skeleton"
import { Textarea } from "@/components/ui/textarea"
import { APIError } from "@/lib/api"
import { can, useGroup, useGroupMembership, useMe, usePerson, useProjects, useUpdateGroup } from "@/lib/queries"
import type { Group } from "@/lib/types"
import { cn } from "@/lib/utils"
import { PersonAvatar } from "@/pages/ExplorePage"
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
  const owner = group.handle
  const me = useMe()
  const publicMode = usePublicMode()
  const projects = useProjects(owner)
  const { join } = useGroupMembership(owner)
  const { pathname } = useLocation()
  const [newProject, setNewProject] = useState(false)
  const [settings, setSettings] = useState(false)
  const name = group.display_name || owner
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
          ) : group.role === "owner" ? (
            <Button size="sm" variant="ghost" className="h-7 text-muted-foreground" onClick={() => setSettings(true)}>
              <Settings /> Settings
            </Button>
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
          <span>
            {group.members} member{group.members === 1 ? "" : "s"}
          </span>
        </span>
      </PageHeader>

      <div className="mx-auto grid w-full max-w-5xl gap-8 p-6">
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
      </div>

      {can.manage(group.role) && <NewProjectDialog open={newProject} onOpenChange={setNewProject} defaultOwner={owner} />}
      {group.role === "owner" && <GroupSettings group={group} open={settings} onOpenChange={setSettings} />}
    </>
  )
}

function GroupSettings({ group, open, onOpenChange }: { group: Group; open: boolean; onOpenChange: (o: boolean) => void }) {
  const update = useUpdateGroup(group.handle)
  const [description, setDescription] = useState(group.description ?? "")
  const [visibility, setVisibility] = useState(group.visibility)
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <form
          className="grid gap-5"
          onSubmit={(e) => {
            e.preventDefault()
            update.mutate(
              { description, visibility },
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
      <div className="mx-auto grid w-full max-w-3xl gap-8 p-6">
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
