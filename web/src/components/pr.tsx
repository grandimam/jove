import { CircleAlert, ExternalLink, GitBranch, GitMerge, GitPullRequest, GitPullRequestClosed, LoaderCircle, type LucideIcon } from "lucide-react"
import { GitHubMark } from "@/components/AuthGate"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import type { PRState, PullRequest } from "@/lib/types"
import { cn } from "@/lib/utils"

// How each pull request state looks. Classes are written out in full so
// Tailwind can see them.
const STATES: Record<PRState, { label: string; icon: LucideIcon; text: string; badge: string }> = {
  opening: { label: "Opening", icon: LoaderCircle, text: "text-muted-foreground", badge: "bg-muted text-muted-foreground" },
  open: { label: "Open", icon: GitPullRequest, text: "text-review", badge: "bg-review/15 text-review" },
  merged: { label: "Merged", icon: GitMerge, text: "text-done", badge: "bg-done/15 text-done" },
  closed: { label: "Closed", icon: GitPullRequestClosed, text: "text-muted-foreground", badge: "bg-muted text-muted-foreground" },
  failed: { label: "Failed", icon: CircleAlert, text: "text-destructive", badge: "bg-destructive/15 text-destructive" },
}

function look(state: PRState) {
  return STATES[state] ?? STATES.open // a state this build doesn't know yet
}

// prLink is the pull request's GitHub URL, if it's one we're happy to link to.
export function prLink(pr?: PullRequest) {
  return pr?.url && /^https:\/\//.test(pr.url) ? pr.url : undefined
}

function describe(pr: PullRequest) {
  if (pr.state === "failed") return `jove couldn't open a pull request${pr.error ? `: ${pr.error}` : ""}`
  if (pr.state === "opening") return "jove is opening a pull request"
  return `Pull request${pr.number ? ` #${pr.number}` : ""} · ${look(pr.state).label.toLowerCase()}`
}

function StateIcon({ state, className }: { state: PRState; className?: string }) {
  const { icon: Icon, text } = look(state)
  return (
    <Icon
      aria-hidden
      className={cn("shrink-0", text, state === "opening" && "animate-spin [animation-duration:1.6s] motion-reduce:animate-none", className)}
    />
  )
}

// PRIndicator is the compact form for cards and list rows: an icon and the
// pull request's number, coloured by state.
export function PRIndicator({ pr, className }: { pr: PullRequest; className?: string }) {
  // Failed ones keep the pull request icon on the board, so they still read as "PR".
  const icon = pr.state === "failed" ? <GitPullRequest aria-hidden className="size-3.5 shrink-0" /> : <StateIcon state={pr.state} className="size-3.5" />
  return (
    <span
      title={describe(pr)}
      className={cn("inline-flex shrink-0 items-center gap-1 text-xs tabular-nums", look(pr.state).text, className)}
    >
      {icon}
      <span aria-hidden>{pr.number ? `#${pr.number}` : pr.state === "opening" ? "Opening PR" : "PR failed"}</span>
      <span className="sr-only">{describe(pr)}</span>
    </span>
  )
}

const NOTES: Partial<Record<PRState, string>> = {
  opening: "jove is pushing the branch and opening the pull request.",
  open: "Merging it on GitHub marks the task done.",
  closed: "Closed without merging, so the task failed. Retry it to have a runner try again.",
}

// PullRequestBlock is the pull request in the task sheet: its state, where it
// lives on GitHub and its branch.
export function PullRequestBlock({ pr }: { pr: PullRequest }) {
  const s = look(pr.state)
  const url = prLink(pr)
  const note = pr.state === "failed" ? pr.error || "jove couldn't open the pull request." : NOTES[pr.state]
  return (
    <div className="flex items-start gap-3 rounded-md border px-3 py-2.5">
      <StateIcon state={pr.state} className="mt-0.5 size-4" />
      <div className="grid min-w-0 flex-1 gap-1">
        <div className="flex flex-wrap items-center gap-2 text-[13px]">
          <span className="font-medium">{pr.number ? `Pull request #${pr.number}` : "Pull request"}</span>
          <Badge variant="secondary" className={cn("h-5 border-transparent text-[11px]", s.badge)}>
            {s.label}
          </Badge>
        </div>
        {pr.branch && (
          <div className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
            <GitBranch className="size-3 shrink-0" />
            <span title={pr.branch} className="truncate font-mono">
              {pr.branch}
            </span>
          </div>
        )}
        {note && <p className={cn("text-xs wrap-anywhere", pr.state === "failed" ? "text-destructive" : "text-muted-foreground")}>{note}</p>}
      </div>
      {url && (
        <Button asChild variant="outline" size="sm" className="h-7 shrink-0">
          <a href={url} target="_blank" rel="noopener noreferrer">
            <GitHubMark className="size-3.5" /> GitHub <ExternalLink className="size-3 text-muted-foreground" />
          </a>
        </Button>
      )}
    </div>
  )
}
