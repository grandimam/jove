import { CopyCommand } from "@/components/CopyCommand"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { accessToken } from "@/lib/api"

export function AddRunnerDialog({
  open,
  onOpenChange,
  project,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  project?: string
}) {
  const local = ["localhost", "127.0.0.1"].includes(location.hostname) && location.port === "7070"
  const env = [
    local ? "" : `export JOVE_SERVER=${location.origin}`,
    accessToken.get() ? "export JOVE_ACCESS_TOKEN=<the server's access token>" : "",
  ].filter(Boolean)
  const steps = [
    { title: "Get the jove binary", command: "make build   # in the jove repo; puts it in bin/jove" },
    ...(env.length > 0 ? [{ title: "Point it at this server", command: env.join("\n") }] : []),
    { title: "Start it", command: `jove runner start -p ${project ?? "<owner>/<project>"}` },
  ]
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Add a runner</DialogTitle>
          <DialogDescription>
            A runner works on tasks from your machine, with your own agent. Your agent's login never leaves your
            machine; jove only sends tasks and receives results.
          </DialogDescription>
        </DialogHeader>
        <ol className="grid gap-4">
          {steps.map((s, i) => (
            <li key={s.title} className="grid gap-2">
              <span className="font-medium">
                {i + 1}. {s.title}
              </span>
              <CopyCommand command={s.command} />
            </li>
          ))}
        </ol>
        <p className="text-xs text-muted-foreground">
          Runs the fake agent for now. Real agents (Claude Code, Codex) arrive with the sandbox.
        </p>
      </DialogContent>
    </Dialog>
  )
}
