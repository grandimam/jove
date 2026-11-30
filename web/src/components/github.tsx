import { ExternalLink, Lock, Globe } from "lucide-react"
import { toast } from "sonner"
import { GitHubMark } from "@/components/AuthGate"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { useAuthStatus, useGroupRepos, useInstallations, useLinkGitHub } from "@/lib/queries"
import type { GitHubAccount, Group, RepoChoice } from "@/lib/types"
import { cn } from "@/lib/utils"

// installLink sends someone to install the jove app on GitHub, and back to
// returnTo afterwards.
export function installLink(installURL: string, returnTo: string) {
  return `${installURL}?state=${encodeURIComponent(returnTo)}`
}

function AccountRow({ account, children }: { account: GitHubAccount; children?: React.ReactNode }) {
  return (
    <div className="flex items-center gap-3 px-3 py-2.5">
      <GitHubMark className="size-4 shrink-0" />
      <div className="min-w-0 flex-1">
        <div className="truncate text-[13px] font-medium">{account.account}</div>
        <div className="truncate text-xs text-muted-foreground">
          {account.account_type === "Organization" ? "Organization" : "Personal account"} ·{" "}
          {account.repository_selection === "all" ? "all repositories" : "selected repositories"}
        </div>
      </div>
      {children}
    </div>
  )
}

// GroupGitHub is the "where the group's repositories live" setting: the
// linked GitHub account, or a choice of the accounts the app is installed on.
export function GroupGitHub({ group, active }: { group: Group; active: boolean }) {
  const status = useAuthStatus()
  const link = useLinkGitHub(group.handle)
  const installs = useInstallations(active && !group.github)
  const install = status.data?.install_url && installLink(status.data.install_url, `/${group.handle}?settings=github`)
  const onError = (e: Error) => toast.error(e.message)

  if (group.github) {
    return (
      <div className="rounded-md border">
        <AccountRow account={group.github}>
          <Button asChild variant="ghost" size="sm" className="h-7 text-muted-foreground">
            <a href={group.github.manage_url} target="_blank" rel="noopener noreferrer">
              Repos <ExternalLink />
            </a>
          </Button>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="h-7 text-muted-foreground"
            disabled={link.isPending}
            onClick={() => link.mutate(null, { onError })}
          >
            Disconnect
          </Button>
        </AccountRow>
      </div>
    )
  }
  if (installs.isPending) return <Skeleton className="h-14 rounded-md" />
  if (installs.error) return <p className="text-xs text-muted-foreground">{installs.error.message}</p>
  return (
    <div className="grid gap-2">
      {installs.data.length > 0 && (
        <div className="divide-y rounded-md border">
          {installs.data.map((a) => (
            <AccountRow key={a.installation_id} account={a}>
              <Button
                type="button"
                size="sm"
                variant="outline"
                className="h-7"
                disabled={link.isPending}
                onClick={() =>
                  link.mutate(a.installation_id, {
                    onSuccess: () => toast.success(`Repositories will live in ${a.account}`),
                    onError,
                  })
                }
              >
                Use
              </Button>
            </AccountRow>
          ))}
        </div>
      )}
      {install && (
        <Button asChild type="button" variant={installs.data.length ? "ghost" : "outline"} size="sm" className="justify-self-start">
          <a href={install}>
            <GitHubMark /> {installs.data.length ? "Install on another account" : "Install the jove app on GitHub"}
          </a>
        </Button>
      )}
    </div>
  )
}

// RepoDraft is a repository choice being made in a form.
export interface RepoDraft {
  mode: "create" | "connect" | "none"
  name: string
  private: boolean
  connect: string
}

export const emptyRepoDraft: RepoDraft = { mode: "create", name: "", private: true, connect: "" }

export function repoChoice(d: RepoDraft): RepoChoice | undefined {
  if (d.mode === "create" && d.name.trim()) return { create: { name: d.name.trim(), private: d.private } }
  if (d.mode === "connect" && d.connect) return { connect: d.connect }
  return undefined
}

export function repoDraftReady(d: RepoDraft) {
  return d.mode === "none" || repoChoice(d) !== undefined
}

// RepoPicker creates a new repository in the group's GitHub account, or
// connects one the jove app can already reach.
export function RepoPicker({
  group,
  draft,
  onChange,
  allowNone,
}: {
  group: Group & { github: GitHubAccount }
  draft: RepoDraft
  onChange: (d: RepoDraft) => void
  allowNone?: boolean
}) {
  const repos = useGroupRepos(group.handle, draft.mode === "connect")
  const set = (patch: Partial<RepoDraft>) => onChange({ ...draft, ...patch })
  const modes: [RepoDraft["mode"], string][] = [
    ["create", "Create new"],
    ["connect", "Connect existing"],
    ...(allowNone ? ([["none", "None for now"]] as [RepoDraft["mode"], string][]) : []),
  ]

  return (
    <div className="grid gap-3">
      <div className="inline-flex w-fit rounded-md border p-0.5">
        {modes.map(([m, label]) => (
          <button
            key={m}
            type="button"
            onClick={() => set({ mode: m })}
            className={cn(
              "rounded-[5px] px-2.5 py-1 text-[13px] text-muted-foreground transition-colors hover:text-foreground",
              draft.mode === m && "bg-accent font-medium text-foreground",
            )}
          >
            {label}
          </button>
        ))}
      </div>

      {draft.mode === "create" && (
        <div className="flex items-center gap-2">
          <div className="flex h-9 min-w-0 flex-1 items-center rounded-md border bg-transparent pl-3 shadow-xs focus-within:border-ring focus-within:ring-[3px] focus-within:ring-ring/50">
            <span className="shrink-0 text-sm text-muted-foreground">{group.github.account}/</span>
            <Input
              aria-label="Repository name"
              value={draft.name}
              onChange={(e) => set({ name: e.target.value })}
              className="h-full border-0 pl-0.5 shadow-none focus-visible:ring-0"
            />
          </div>
          <div className="inline-flex shrink-0 rounded-md border p-0.5">
            {([
              [true, Lock, "Private"],
              [false, Globe, "Public"],
            ] as const).map(([priv, Icon, label]) => (
              <button
                key={label}
                type="button"
                onClick={() => set({ private: priv })}
                className={cn(
                  "inline-flex items-center gap-1 rounded-[5px] px-2 py-1 text-xs text-muted-foreground",
                  draft.private === priv && "bg-accent font-medium text-foreground",
                )}
              >
                <Icon className="size-3" /> {label}
              </button>
            ))}
          </div>
        </div>
      )}

      {draft.mode === "connect" &&
        (repos.isPending ? (
          <Skeleton className="h-9 rounded-md" />
        ) : repos.error ? (
          <p className="text-xs text-destructive">{repos.error.message}</p>
        ) : (
          <Select value={draft.connect} onValueChange={(v) => set({ connect: v })}>
            <SelectTrigger className="w-full">
              <SelectValue placeholder={repos.data.length ? "Choose a repository" : "The jove app can't reach any repositories yet"} />
            </SelectTrigger>
            <SelectContent>
              {repos.data.map((r) => (
                <SelectItem key={r.full_name} value={r.full_name}>
                  {r.full_name}
                  {r.private && <Lock className="size-3 text-muted-foreground" />}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        ))}

      {draft.mode !== "none" && (
        <p className="text-xs text-muted-foreground">
          {draft.mode === "create"
            ? `Created in ${group.github.account} with a README, so it has a main branch.`
            : "Only repositories the jove app can reach are listed. "}
          {draft.mode === "connect" && (
            <a href={group.github.manage_url} target="_blank" rel="noopener noreferrer" className="underline-offset-2 hover:underline">
              Choose them on GitHub
            </a>
          )}
        </p>
      )}
    </div>
  )
}
