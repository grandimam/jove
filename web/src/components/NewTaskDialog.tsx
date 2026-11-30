import { useState } from "react"
import { useNavigate } from "react-router"
import { toast } from "sonner"
import { Tag } from "@/components/badges"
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
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"
import { parseTags } from "@/lib/board"
import { useCreateTask } from "@/lib/queries"
import type { Priority } from "@/lib/types"

export function NewTaskDialog({
  open,
  onOpenChange,
  owner,
  project,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  owner: string
  project: string
}) {
  const create = useCreateTask(owner, project)
  const navigate = useNavigate()
  const [title, setTitle] = useState("")
  const [spec, setSpec] = useState("")
  const [tags, setTags] = useState("")
  const [priority, setPriority] = useState<Priority>("normal")
  const parsedTags = parseTags(tags)

  function close(next: boolean) {
    if (!next) {
      setTitle("")
      setSpec("")
      setTags("")
      setPriority("normal")
      create.reset()
    }
    onOpenChange(next)
  }

  function submit() {
    if (!title.trim() || create.isPending) return
    create.mutate(
      { title: title.trim(), spec: spec.trim() || undefined, tags: parsedTags, priority },
      {
        onSuccess: (t) => {
          toast.success(`Queued #${t.number}`, {
            description: t.title,
            action: { label: "Open", onClick: () => navigate(`/${owner}/${project}/${t.number}`) },
          })
          close(false)
        },
      },
    )
  }

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent className="sm:max-w-xl">
        <form
          className="grid gap-5"
          onSubmit={(e) => {
            e.preventDefault()
            submit()
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
              e.preventDefault()
              submit()
            }
          }}
        >
          <DialogHeader>
            <DialogTitle>New task</DialogTitle>
            <DialogDescription>
              Queued for {owner}/{project}. The next free runner picks it up.
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-2">
            <Label htmlFor="task-title">Title</Label>
            <Input
              id="task-title"
              autoFocus
              maxLength={200}
              placeholder="Add search by ingredient"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
            />
          </div>
          <div className="grid gap-2">
            <Label htmlFor="task-spec">Spec</Label>
            <Textarea
              id="task-spec"
              rows={7}
              className="font-mono text-[13px]"
              placeholder={"What should be true when this is done?\n\n- Users can type ingredients\n- Results are ranked by overlap\n- Tests pass"}
              value={spec}
              onChange={(e) => setSpec(e.target.value)}
            />
            <p className="text-xs text-muted-foreground">Markdown works. The agent reads this, so be specific.</p>
          </div>
          <div className="grid grid-cols-[minmax(0,3fr)_minmax(0,2fr)] gap-3">
            <div className="grid content-start gap-2">
              <Label htmlFor="task-tags">Tags</Label>
              <Input id="task-tags" placeholder="backend, tests" value={tags} onChange={(e) => setTags(e.target.value)} />
              {parsedTags.length > 0 && (
                <div className="flex flex-wrap gap-1">
                  {parsedTags.map((t) => (
                    <Tag key={t}>{t}</Tag>
                  ))}
                </div>
              )}
            </div>
            <div className="grid content-start gap-2">
              <Label>Priority</Label>
              <Select value={priority} onValueChange={(v) => setPriority(v as Priority)}>
                <SelectTrigger className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="high">High</SelectItem>
                  <SelectItem value="normal">Normal</SelectItem>
                  <SelectItem value="low">Low</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>
          {create.error && <p className="text-sm text-destructive">{create.error.message}</p>}
          <DialogFooter className="items-center">
            <span className="mr-auto hidden text-xs text-muted-foreground sm:inline">⌘/Ctrl + Enter to queue</span>
            <Button type="button" variant="ghost" onClick={() => close(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={!title.trim() || create.isPending}>
              {create.isPending ? "Queuing…" : "Queue task"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
