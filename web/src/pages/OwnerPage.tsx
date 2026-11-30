import { FolderGit2, Globe, Lock } from "lucide-react"
import { useState } from "react"
import { useParams } from "react-router"
import { GroupMark } from "@/components/icons"
import { InsightsView } from "@/components/insights/InsightsView"
import { NewProjectDialog } from "@/components/NewProjectDialog"
import { PageHeader } from "@/components/PageHeader"
import { EmptyState, ErrorState } from "@/components/states"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { APIError } from "@/lib/api"
import { useGroups, useMe, useProjects } from "@/lib/queries"
import { NotFoundPage } from "@/pages/NotFoundPage"

// OwnerPage is a group's (or your own) overview: what the group's runners
// have been doing. Its projects live in the sidebar, so they aren't listed
// again here, and creating one happens from the sidebar's + as well.
export function OwnerPage() {
  const { owner = "" } = useParams()
  const me = useMe()
  const groups = useGroups()
  const projects = useProjects(owner)
  const [newProject, setNewProject] = useState(false)

  if (projects.error instanceof APIError && projects.error.status === 404) return <NotFoundPage />
  const group = groups.data?.find((g) => g.handle === owner)
  const isMe = me.data?.handle === owner
  const canManage = isMe || group?.role === "owner" || group?.role === "maintainer"
  const name = group?.display_name || (isMe ? "Personal" : owner)

  return (
    <>
      <PageHeader>
        <GroupMark handle={owner} className="mr-1 size-5 text-[10px]" />
        <span className="truncate font-medium">{name}</span>
        {group && (
          <span className="ml-2 hidden items-center gap-2 text-xs text-muted-foreground sm:inline-flex">
            <span className="capitalize">{group.primary_owner === me.data?.handle ? "Primary owner" : group.role}</span>
            <span aria-hidden="true">·</span>
            <span className="inline-flex items-center gap-1 capitalize">
              {group.visibility === "public" ? <Globe className="size-3" /> : <Lock className="size-3" />}
              {group.visibility}
            </span>
          </span>
        )}
      </PageHeader>

      <div className="mx-auto grid w-full max-w-5xl gap-8 p-6">
        {projects.error ? (
          <ErrorState error={projects.error} onRetry={() => projects.refetch()} />
        ) : projects.isPending ? (
          <Skeleton className="h-64 rounded-lg" />
        ) : projects.data.length === 0 ? (
          <EmptyState
            icon={FolderGit2}
            title="No projects yet"
            action={canManage && <Button onClick={() => setNewProject(true)}>Create a project</Button>}
          >
            A project is a repository plus a board of tasks for the group's runners.
          </EmptyState>
        ) : (
          <InsightsView owner={owner} />
        )}
      </div>

      <NewProjectDialog open={newProject} onOpenChange={setNewProject} defaultOwner={owner} />
    </>
  )
}
