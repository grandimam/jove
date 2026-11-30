import type { ReactNode } from "react"
import { Link } from "react-router"
import { Badge } from "@/components/ui/badge"
import { ago } from "@/lib/time"
import { useProject } from "@/pages/project"

export function SettingsView() {
  const { owner, project, info } = useProject()
  return (
    <div className="mx-auto grid w-full max-w-3xl gap-6 p-6">
      <Section title="General">
        <Field label="Owner">
          <Link to={`/${owner}`} className="hover:underline">
            {owner}
          </Link>
        </Field>
        <Field label="Name">{project}</Field>
        <Field label="Repository">
          {info?.repo_url ? (
            <a href={info.repo_url} target="_blank" rel="noopener noreferrer" className="hover:underline">
              {info.repo_url}
            </a>
          ) : (
            <span className="text-muted-foreground">Not set</span>
          )}
        </Field>
        {info && <Field label="Created">{ago(info.created_at)}</Field>}
      </Section>

      <Section title="Repository access" soon>
        <p className="text-muted-foreground">
          Install the jove GitHub App on this repository. Runners then get a read-only token that lasts an hour, and
          their changes come back to jove, which opens the pull request. No runner ever holds write access.
        </p>
      </Section>

      <Section title="Who can run tasks" soon>
        <p className="text-muted-foreground">
          Private groups: members. Public groups: anyone who joins. Only maintainers add tasks to public groups,
          because a task is instructions that run on other people's machines.
        </p>
      </Section>
    </div>
  )
}

function Section({ title, soon, children }: { title: string; soon?: boolean; children: ReactNode }) {
  return (
    <section className="rounded-lg border">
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
