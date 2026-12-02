import { useState } from "react"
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
import { useCreateGroup } from "@/lib/queries"

const HANDLE = /^[a-z0-9](?:[a-z0-9]|-(?=[a-z0-9])){0,38}$/

export function NewGroupDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const create = useCreateGroup()
  const navigate = useNavigate()
  const [handle, setHandle] = useState("")
  const [name, setName] = useState("")
  const valid = HANDLE.test(handle)

  function close(next: boolean) {
    if (!next) {
      setHandle("")
      setName("")
      create.reset()
    }
    onOpenChange(next)
  }

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent>
        <form
          onSubmit={(e) => {
            e.preventDefault()
            create.mutate(
              { handle, displayName: name.trim() },
              {
                onSuccess: (g) => {
                  toast.success(`Created ${g.handle}`, { description: "You're its owner." })
                  close(false)
                  navigate(`/${g.handle}`)
                },
              },
            )
          }}
          className="grid gap-5"
        >
          <DialogHeader>
            <DialogTitle>New group</DialogTitle>
            <DialogDescription>
              A group shares work on projects. You'll be its owner.
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-2">
            <Label htmlFor="group-handle">Handle</Label>
            <div className="flex items-center rounded-md border focus-within:ring-[3px] focus-within:ring-ring/50">
              <span className="pl-3 text-sm text-muted-foreground">{location.host}/</span>
              <Input
                id="group-handle"
                autoFocus
                className="border-0 pl-0.5 shadow-none focus-visible:ring-0"
                placeholder="weekend-hackers"
                value={handle}
                onChange={(e) => setHandle(e.target.value.toLowerCase())}
              />
            </div>
            <p className="text-xs text-muted-foreground">Lowercase letters, digits and single hyphens.</p>
          </div>
          <div className="grid gap-2">
            <Label htmlFor="group-name">Display name</Label>
            <Input id="group-name" placeholder="Weekend Hackers" value={name} onChange={(e) => setName(e.target.value)} />
          </div>
          {create.error && <p className="text-sm text-destructive">{create.error.message}</p>}
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => close(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={!valid || create.isPending}>
              {create.isPending ? "Creating…" : "Create group"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
