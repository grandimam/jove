import { useState } from "react"
import { Play } from "lucide-react"
import { toast } from "sonner"
import { CopyCommand } from "@/components/CopyCommand"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Switch } from "@/components/ui/switch"
import { desktopError, getDesktop } from "@/lib/desktop"
import { useProjects } from "@/lib/queries"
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
  const desktop = getDesktop()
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
        {desktop ? (
          <StartHere project={project} agent={agent} setAgent={setAgent} trust={trust} setTrust={setTrust} onStarted={() => onOpenChange(false)} />
        ) : (
          <ol className="grid gap-4">
            <Step n={1} title="Install jove">
              <CopyCommand wrap command="curl -fsSL https://tools.grandimam.net/jove/install.sh | sh" />
            </Step>
            <Step n={2} title="Sign in from this machine">
              <CopyCommand wrap command="jove login" />
            </Step>
            <Step n={3} title="Choose your agent">
              <AgentPicker agent={agent} setAgent={setAgent} />
            </Step>
            <Step n={4} title="Start the runner">
              <SandboxNote />
              <TrustSwitch trust={trust} setTrust={setTrust} />
              <CopyCommand wrap command={start} />
              <p className="text-xs text-muted-foreground">
                Each runner works on one task at a time. For more at once, start another in a new terminal with a name
                of its own, like <code className="font-mono whitespace-nowrap">--name second</code>.
              </p>
            </Step>
          </ol>
        )}
      </DialogContent>
    </Dialog>
  )
}

// StartHere starts the runner on this computer, in the desktop app. The app
// carries jove and signs this computer in when it needs to, so there's
// nothing to install or type.
function StartHere({
  project,
  agent,
  setAgent,
  trust,
  setTrust,
  onStarted,
}: {
  project?: string
  agent: AgentID
  setAgent: (a: AgentID) => void
  trust: boolean
  setTrust: (t: boolean) => void
  onStarted: () => void
}) {
  const [chosen, setChosen] = useState<string>()
  const [starting, setStarting] = useState(false)
  const projects = useProjects()
  const target = project ?? chosen

  const startRunner = async () => {
    const desktop = getDesktop()
    if (!desktop || !target) return
    setStarting(true)
    try {
      const r = await desktop.startRunner({ project: target, agent, trustTasks: trust })
      toast.success(`Runner ${r.name} starting for ${target}`, {
        description: "It shows in the menu bar, and keeps going with the window closed. Add more to work on several tasks at once.",
      })
      onStarted()
    } catch (err) {
      toast.error("Couldn't start the runner", { description: desktopError(err) })
    } finally {
      setStarting(false)
    }
  }

  let n = 0
  return (
    <ol className="grid gap-4">
      {!project && (
        <Step n={++n} title="Choose a project">
          <Select value={chosen} onValueChange={setChosen}>
            <SelectTrigger className="w-full">
              <SelectValue placeholder={projects.isPending ? "Loading projects…" : "Choose a project"} />
            </SelectTrigger>
            <SelectContent>
              {(projects.data ?? []).map((p) => (
                <SelectItem key={`${p.owner}/${p.name}`} value={`${p.owner}/${p.name}`}>
                  {p.owner}/{p.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Step>
      )}
      <Step n={++n} title="Choose your agent">
        <AgentPicker agent={agent} setAgent={setAgent} />
      </Step>
      <Step n={++n} title="Start it on this computer">
        <SandboxNote />
        <TrustSwitch trust={trust} setTrust={setTrust} />
        <Button onClick={startRunner} disabled={!target || starting} className="w-fit">
          <Play /> {starting ? "Starting…" : "Start runner"}
        </Button>
      </Step>
    </ol>
  )
}

function AgentPicker({ agent, setAgent }: { agent: AgentID; setAgent: (a: AgentID) => void }) {
  const agentName = AGENTS.find((a) => a.id === agent)?.name
  return (
    <>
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
        {agentName} must be installed and signed in on this machine. The runner uses that login, and jove never sees it.
      </p>
    </>
  )
}

function SandboxNote() {
  return (
    <p className="text-xs text-muted-foreground">
      On macOS, and on Linux with bubblewrap installed, every task runs in a sandbox: the agent can run commands, but
      sees only a fresh clone of the repository and reaches only its own servers.
    </p>
  )
}

function TrustSwitch({ trust, setTrust }: { trust: boolean; setTrust: (t: boolean) => void }) {
  return (
    <label className="flex cursor-pointer items-start gap-3 rounded-md border px-3 py-2.5">
      <span className="grid flex-1 gap-1">
        <span className="text-[13px] font-medium">Without a sandbox, let the agent run commands</span>
        <span className="text-xs text-muted-foreground">
          On a machine without a sandbox the agent can only edit files in the clone. With{" "}
          <code className="font-mono whitespace-nowrap">--trust-tasks</code> it can also run commands there, as you, like
          installing packages or running tests. Tasks are written by other people, so only turn this on if you trust
          everyone who can add them.
        </span>
      </span>
      <Switch checked={trust} onCheckedChange={setTrust} className="mt-0.5" />
    </label>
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
