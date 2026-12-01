import { useState } from "react"
import { CopyCommand } from "@/components/CopyCommand"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Switch } from "@/components/ui/switch"
import { cn } from "@/lib/utils"

const AGENTS = [
  { id: "claude", name: "Claude Code" },
  { id: "codex", name: "Codex" },
  { id: "opencode", name: "opencode" },
] as const

type AgentID = (typeof AGENTS)[number]["id"]

export function AddRunnerDialog({
  open,
  onOpenChange,
  project,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  project?: string
}) {
  const [agent, setAgent] = useState<AgentID>("claude")
  const [trust, setTrust] = useState(false)
  const agentName = AGENTS.find((a) => a.id === agent)?.name
  const start = `jove runner start -p ${project ?? "<owner>/<project>"} --agent ${agent}${trust ? " --trust-tasks" : ""}`

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Add a runner</DialogTitle>
          <DialogDescription>
            A runner works on tasks from your machine, with your own coding agent. jove sends it tasks and turns the
            changes it sends back into pull requests.
          </DialogDescription>
        </DialogHeader>
        <ol className="grid gap-4">
          <Step n={1} title="Install jove">
            <CopyCommand wrap command="curl -fsSL https://jove.run/install.sh | sh" />
          </Step>
          <Step n={2} title="Sign in from this machine">
            <CopyCommand wrap command={`jove login --server ${location.origin}`} />
          </Step>
          <Step n={3} title="Choose your agent">
            <div role="radiogroup" aria-label="Agent" className="inline-flex w-fit rounded-md border p-0.5">
              {AGENTS.map((a) => (
                <button
                  key={a.id}
                  type="button"
                  role="radio"
                  aria-checked={agent === a.id}
                  onClick={() => setAgent(a.id)}
                  className={cn(
                    "rounded-[5px] px-2.5 py-1 text-[13px] text-muted-foreground transition-colors hover:text-foreground",
                    agent === a.id && "bg-accent font-medium text-foreground",
                  )}
                >
                  {a.name}
                </button>
              ))}
            </div>
            <p className="text-xs text-muted-foreground">
              {agentName} must be installed and signed in on this machine. The runner uses that login, and jove never
              sees it.
            </p>
          </Step>
          <Step n={4} title="Start the runner">
            <p className="text-xs text-muted-foreground">
              On macOS, and on Linux with bubblewrap installed, every task runs in a sandbox: the agent can run commands,
              but sees only a fresh clone of the repository and reaches only its own servers.
            </p>
            <label className="flex cursor-pointer items-start gap-3 rounded-md border px-3 py-2.5">
              <span className="grid flex-1 gap-1">
                <span className="text-[13px] font-medium">Without a sandbox, let the agent run commands</span>
                <span className="text-xs text-muted-foreground">
                  On a machine without a sandbox the agent can only edit files in the clone. With{" "}
                  <code className="font-mono whitespace-nowrap">--trust-tasks</code> it can also run commands there, as you,
                  like installing packages or running tests. Tasks are written by other people, so only turn this on if you
                  trust everyone who can add them.
                </span>
              </span>
              <Switch checked={trust} onCheckedChange={setTrust} className="mt-0.5" />
            </label>
            <CopyCommand wrap command={start} />
          </Step>
        </ol>
      </DialogContent>
    </Dialog>
  )
}

function Step({ n, title, children }: { n: number; title: string; children: React.ReactNode }) {
  return (
    <li className="grid gap-2">
      <span className="font-medium">
        {n}. {title}
      </span>
      {children}
    </li>
  )
}
