import { useState, type ReactNode } from "react"
import { usePageClass } from "@/components/mode"
import { Link } from "react-router"
import { toast } from "sonner"
import { GitHubMark } from "@/components/AuthGate"
import { emptyRepoDraft, repoChoice, RepoPicker, type RepoDraft } from "@/components/github"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { can, useGroup, useSetProjectRepo } from "@/lib/queries"
import { ago } from "@/lib/time"
import { useProject } from "@/pages/project"

export function SettingsView() {
  const pageClass = usePageClass("mx-auto grid w-full max-w-3xl gap-6 p-6", "grid max-w-6xl gap-6 py-6")
  const { owner, project, info } = useProject()
  return (
    <div className={pageClass}>
      <Section title="General">
        <Field label="Owner">
          <Link to={`/${owner}`} className="hover:underline">
            {owner}
          </Link>
        </Field>
        <Field label="Name">{project}</Field>
        {info && <Field label="Created">{ago(info.created_at)}</Field>}
      </Section>

      <RepositorySection />

      <Section title="Who can run tasks" soon>
        <p className="text-muted-foreground">
          Private groups: members. Public groups: anyone who joins. Only maintainers add tasks to public groups,
          because a task is instructions that run on other people's machines.
        </p>
      </Section>
    </div>
  )
}

function RepositorySection() {
  const { owner, project, info } = useProject()
  const group = useGroup(owner)
  const setRepo = useSetProjectRepo(owner, project)
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState<RepoDraft>({ ...emptyRepoDraft, name: project })
  const manage = can.manage(group.data?.role)
  const linked = group.data?.github ? { ...group.data, github: group.data.github } : undefined
  const choice = repoChoice(draft)

  const current = info?.github_repo ? (
    <div className="flex items-center gap-3">
      <GitHubMark className="size-4 shrink-0" />
      <a href={info.repo_url} target="_blank" rel="noopener noreferrer" className="min-w-0 flex-1 truncate font-medium hover:underline">
        {info.github_repo}
      </a>
      {manage && linked && !editing && (
        <Button size="sm" variant="ghost" className="h-7 text-muted-foreground" onClick={() => setEditing(true)}>
          Change
        </Button>
      )}
    </div>
  ) : info?.repo_url ? (
    <a href={info.repo_url} target="_blank" rel="noopener noreferrer" className="truncate hover:underline">
      {info.repo_url}
    </a>
  ) : null

  return (
    <Section title="Repository">
      {current}
      {(!info?.github_repo || editing) &&
        (!group.data ? (
          !current && <p className="text-muted-foreground">Repositories come with group projects.</p>
        ) : !manage ? (
          !current && <p className="text-muted-foreground">No repository connected yet. An owner or maintainer can connect one.</p>
        ) : !linked ? (
          <p className="text-muted-foreground">
            {group.data.role === "owner" ? (
              <>
                <Link to={`/${owner}?settings=github`} className="text-foreground underline-offset-2 hover:underline">
                  Connect {owner} to GitHub
                </Link>{" "}
                to create or connect this project's repository.
              </>
            ) : (
              `${owner} isn't connected to GitHub yet. An owner can connect it from the group's settings.`
            )}
          </p>
        ) : (
          <form
            className="grid gap-3"
            onSubmit={(e) => {
              e.preventDefault()
              if (!choice) return
              setRepo.mutate(choice, {
                onSuccess: (p) => {
                  if (p.warning) toast.warning(p.warning, { duration: 15_000 })
                  else toast.success(`Connected ${p.github_repo}`)
                  setEditing(false)
                },
                onError: (err) => toast.error(err.message),
              })
            }}
          >
            <RepoPicker group={linked} draft={draft} onChange={setDraft} />
            <div className="flex gap-2">
              <Button type="submit" size="sm" disabled={!choice || setRepo.isPending}>
                {draft.mode === "create" ? "Create repository" : "Connect"}
              </Button>
              {editing && (
                <Button type="button" size="sm" variant="ghost" onClick={() => setEditing(false)}>
                  Cancel
                </Button>
              )}
            </div>
          </form>
        ))}
      <p className="text-xs text-muted-foreground">
        For each task, the runner gets a read-only token for this repository that lasts about an hour, and works in a
        fresh clone. jove opens the pull request; runners never get write access.
      </p>
    </Section>
  )
}

function Section({ title, soon, children }: { title: string; soon?: boolean; children: ReactNode }) {
  return (
    <section className="rounded-xl border bg-card shadow-xs">
      <header className="flex items-center gap-2 border-b px-4 py-2.5">
        <h3 className="text-[13px] font-semibold">{title}</h3>
        {soon && (
          <Badge variant="secondary" className="text-[11px] font-normal">
            Coming next
          </Badge>
        )}
      </header>
      <div className="grid gap-3 px-4 py-3 text-[13px]">{children}</div>
    </section>
  )
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[120px_1fr] gap-3">
      <span className="text-muted-foreground">{label}</span>
      <span className="min-w-0 truncate">{children}</span>
    </div>
  )
}
