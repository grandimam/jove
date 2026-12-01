import { Check, Copy, Link2 } from "lucide-react"
import { useState } from "react"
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
import { Skeleton } from "@/components/ui/skeleton"
import { aRole, EXPIRY_CHOICES, expiresIn, memberRules, roleInfo, useCreateInvite, useInvites, useRevokeInvite } from "@/lib/members"
import type { Group, Invite, InviteRole } from "@/lib/types"

const USE_CHOICES = [
  { label: "No limit", uses: 0 },
  { label: "Once", uses: 1 },
  { label: "5 times", uses: 5 },
  { label: "10 times", uses: 10 },
  { label: "25 times", uses: 25 },
]

// InviteDialog makes invite links for a group and lists the ones still
// working, for owners and maintainers.
export function InviteDialog({ group, open, onOpenChange }: { group: Group; open: boolean; onOpenChange: (o: boolean) => void }) {
  const roles = memberRules.invitable(group.role)
  const [role, setRole] = useState<InviteRole>("member")
  const [expiry, setExpiry] = useState(String(7 * 86_400))
  const [uses, setUses] = useState("0")
  const [made, setMade] = useState<Invite | null>(null)
  const create = useCreateInvite(group.handle)
  const name = group.display_name || group.handle

  function close(next: boolean) {
    if (!next) {
      setMade(null)
      create.reset()
    }
    onOpenChange(next)
  }

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent className="gap-5 sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Invite people to {name}</DialogTitle>
          <DialogDescription>Anyone with the link can sign in and join with the role you pick, until it expires.</DialogDescription>
        </DialogHeader>

        {made?.url ? (
          <div className="grid min-w-0 gap-2">
            <Label htmlFor="invite-link">Invite link</Label>
            <CopyLink url={made.url} />
            <p className="text-xs text-muted-foreground">
              Joins as {aRole(made.role)}, expires {expiresIn(made.expires_at)}
              {made.max_uses ? `, works ${made.max_uses === 1 ? "once" : `${made.max_uses} times`}` : ""}. Copy it now: jove keeps
              only a fingerprint of the link and can't show it again.
            </p>
            <DialogFooter className="mt-2">
              <Button type="button" variant="ghost" onClick={() => setMade(null)}>
                Make another
              </Button>
              <Button type="button" onClick={() => close(false)}>
                Done
              </Button>
            </DialogFooter>
          </div>
        ) : (
          <form
            className="grid gap-4"
            onSubmit={(e) => {
              e.preventDefault()
              create.mutate(
                { role, expires_in: Number(expiry), max_uses: Number(uses) || undefined },
                { onSuccess: (inv) => setMade(inv) },
              )
            }}
          >
            <div className="grid gap-2">
              <Label htmlFor="invite-role">Role</Label>
              <Select value={role} onValueChange={(v) => setRole(v as InviteRole)}>
                <SelectTrigger id="invite-role" className="w-full">
                  <SelectValue>{roleInfo[role].label}</SelectValue>
                </SelectTrigger>
                <SelectContent position="popper">
                  {roles.map((r) => (
                    <SelectItem key={r} value={r} className="py-2">
                      <span className="grid gap-0.5">
                        <span className="text-[13px]">{roleInfo[r].label}</span>
                        <span className="text-xs text-muted-foreground">{roleInfo[r].blurb}</span>
                      </span>
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="grid grid-cols-2 gap-3">
              <div className="grid gap-2">
                <Label htmlFor="invite-expiry">Expires after</Label>
                <Select value={expiry} onValueChange={setExpiry}>
                  <SelectTrigger id="invite-expiry" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent position="popper">
                    {EXPIRY_CHOICES.map((c) => (
                      <SelectItem key={c.seconds} value={String(c.seconds)}>
                        {c.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="grid gap-2">
                <Label htmlFor="invite-uses">Can be used</Label>
                <Select value={uses} onValueChange={setUses}>
                  <SelectTrigger id="invite-uses" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent position="popper">
                    {USE_CHOICES.map((c) => (
                      <SelectItem key={c.uses} value={String(c.uses)}>
                        {c.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            </div>
            {create.error && <p className="text-sm text-destructive">{create.error.message}</p>}
            <DialogFooter>
              <Button type="button" variant="ghost" onClick={() => close(false)}>
                Cancel
              </Button>
              <Button type="submit" disabled={create.isPending}>
                <Link2 /> {create.isPending ? "Creating…" : "Create link"}
              </Button>
            </DialogFooter>
          </form>
        )}

        <ActiveInvites group={group} open={open} />
      </DialogContent>
    </Dialog>
  )
}

// CopyLink shows a fresh invite link with a button that copies it.
function CopyLink({ url }: { url: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <div className="flex min-w-0 gap-2">
      <Input
        id="invite-link"
        readOnly
        value={url}
        onFocus={(e) => e.currentTarget.select()}
        className="min-w-0 flex-1 bg-muted/50 font-mono text-xs"
      />
      <Button
        type="button"
        variant="outline"
        className="w-24"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(url)
            setCopied(true)
            setTimeout(() => setCopied(false), 1500)
          } catch {
            toast.error("Couldn't copy; select the link and copy it yourself")
          }
        }}
      >
        {copied ? <Check /> : <Copy />} {copied ? "Copied" : "Copy"}
      </Button>
    </div>
  )
}

// ActiveInvites lists the group's links that still work, with a way to
// revoke each.
function ActiveInvites({ group, open }: { group: Group; open: boolean }) {
  const invites = useInvites(group.handle, open)
  const revoke = useRevokeInvite(group.handle)
  if (invites.error) return <p className="text-xs text-muted-foreground">{invites.error.message}</p>
  return (
    <section className="grid min-w-0 gap-2 border-t pt-4">
      <h3 className="text-[13px] font-medium">
        Active links {invites.data && <span className="font-normal text-muted-foreground">· {invites.data.length}</span>}
      </h3>
      {!invites.data ? (
        <Skeleton className="h-12 rounded-md" />
      ) : invites.data.length === 0 ? (
        <p className="text-xs text-muted-foreground">No links are working right now.</p>
      ) : (
        <div className="max-h-56 divide-y overflow-y-auto rounded-md border">
          {invites.data.map((inv) => (
            <div key={inv.id} className="flex items-center gap-3 px-3 py-2">
              <Link2 className="size-3.5 shrink-0 text-muted-foreground" />
              <div className="min-w-0 flex-1">
                <div className="text-[13px] font-medium">{roleInfo[inv.role].label}</div>
                <div className="truncate text-xs text-muted-foreground">
                  by {inv.created_by} · expires {expiresIn(inv.expires_at)} ·{" "}
                  {inv.max_uses ? `${inv.uses} of ${inv.max_uses} used` : `${inv.uses} used`}
                </div>
              </div>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="h-7 text-muted-foreground"
                disabled={revoke.isPending && revoke.variables === inv.id}
                onClick={() =>
                  revoke.mutate(inv.id, {
                    onSuccess: () => toast.success("Link revoked", { description: "It no longer lets anyone join." }),
                    onError: (e) => toast.error(e.message),
                  })
                }
              >
                Revoke
              </Button>
            </div>
          ))}
        </div>
      )}
    </section>
  )
}
