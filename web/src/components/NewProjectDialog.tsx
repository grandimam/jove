import { useEffect, useState } from "react"
import { useNavigate } from "react-router"
import { toast } from "sonner"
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
import { useCreateProject, useGroups, useMe } from "@/lib/queries"

const NAME = /^[a-z0-9](?:[a-z0-9._-]*[a-z0-9])?$/

export function NewProjectDialog({
  open,
  onOpenChange,
  defaultOwner,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  defaultOwner?: string
}) {
  const me = useMe()
  const groups = useGroups()
  const create = useCreateProject()
  const navigate = useNavigate()

  // Projects can live in groups you own or maintain, or under your handle.
  const owners = [
    ...(groups.data ?? []).filter((g) => g.role === "owner" || g.role === "maintainer").map((g) => g.handle),
    ...(me.data ? [me.data.handle] : []),
  ]
  const [owner, setOwner] = useState("")
  const [name, setName] = useState("")
  const [repo, setRepo] = useState("")

  useEffect(() => {
    if (open && !owner && owners.length > 0) {
      setOwner(defaultOwner && owners.includes(defaultOwner) ? defaultOwner : owners[0])
    }
  }, [open, owner, owners, defaultOwner])

  function close(next: boolean) {
    if (!next) {
      setOwner("")
      setName("")
      setRepo("")
      create.reset()
    }
    onOpenChange(next)
  }

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent>
        <form
          className="grid gap-5"
          onSubmit={(e) => {
            e.preventDefault()
            create.mutate(
              { owner, name, repoURL: repo.trim() },
              {
                onSuccess: (p) => {
                  toast.success(`Created ${p.owner}/${p.name}`)
                  close(false)
                  navigate(`/${p.owner}/${p.name}`)
                },
              },
            )
          }}
        >
          <DialogHeader>
            <DialogTitle>New project</DialogTitle>
            <DialogDescription>A project is a repository with its own task board.</DialogDescription>
          </DialogHeader>
          <div className="grid grid-cols-[minmax(0,2fr)_minmax(0,3fr)] gap-3">
            <div className="grid gap-2">
              <Label>Owner</Label>
              <Select value={owner} onValueChange={setOwner}>
                <SelectTrigger className="w-full">
                  <SelectValue placeholder="Choose" />
                </SelectTrigger>
                <SelectContent>
                  {owners.map((o) => (
                    <SelectItem key={o} value={o}>
                      {o}
                      {o === me.data?.handle && <span className="text-muted-foreground"> (you)</span>}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="grid gap-2">
              <Label htmlFor="project-name">Name</Label>
              <Input
                id="project-name"
                autoFocus
                placeholder="recipe-app"
                value={name}
                onChange={(e) => setName(e.target.value.toLowerCase())}
              />
            </div>
          </div>
          <div className="grid gap-2">
            <Label htmlFor="project-repo">Repository</Label>
            <Input
              id="project-repo"
              placeholder="https://github.com/weekend-hackers/recipe-app"
              value={repo}
              onChange={(e) => setRepo(e.target.value)}
            />
            <p className="text-xs text-muted-foreground">
              Optional for now. Runners will get access through the jove GitHub App.
            </p>
          </div>
          {create.error && <p className="text-sm text-destructive">{create.error.message}</p>}
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => close(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={!owner || !NAME.test(name) || create.isPending}>
              {create.isPending ? "Creating…" : "Create project"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
