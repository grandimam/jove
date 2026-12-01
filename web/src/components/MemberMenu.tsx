import { Crown, MoreHorizontal, UserMinus } from "lucide-react"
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
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { aRole, memberRules, roleInfo, useMemberActions } from "@/lib/members"
import type { Group, Member, MemberRole } from "@/lib/types"

// MemberMenu is the "…" on a row of the members list: change the member's
// role, hand them the group, or remove them, as far as the viewer may. It
// renders an empty slot when there's nothing to offer, so rows line up.
export function MemberMenu({ group, member, me }: { group: Group; member: Member; me?: string }) {
  const roles = memberRules.assignable(group.role, member, group.primary_owner)
  const removable = memberRules.removable(group.role, member, group.primary_owner)
  const transferable = memberRules.transferable(me, member, group.primary_owner)
  const { setRole, remove, transfer } = useMemberActions(group.handle)
  const [confirm, setConfirm] = useState<"remove" | "transfer" | null>(null)
  const who = member.display_name || member.handle
  const groupName = group.display_name || group.handle

  if (member.handle === me || (roles.length === 0 && !removable && !transferable)) {
    return <span className="size-7 shrink-0" aria-hidden="true" />
  }
  const close = () => setConfirm(null)

  return (
    <>
      <DropdownMenu modal={false}>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon" className="size-7 shrink-0 text-muted-foreground" aria-label={`Manage ${who}`}>
            <MoreHorizontal />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-52">
          {roles.length > 0 && (
            <>
              <DropdownMenuLabel className="text-xs font-normal text-muted-foreground">Role</DropdownMenuLabel>
              <DropdownMenuRadioGroup
                value={member.role}
                onValueChange={(role) =>
                  setRole.mutate(
                    { handle: member.handle, role: role as MemberRole },
                    {
                      onSuccess: (m) => toast.success(`${who} is now ${aRole(m.role as MemberRole)}`),
                      onError: (e) => toast.error(e.message),
                    },
                  )
                }
              >
                {roles.map((r) => (
                  <DropdownMenuRadioItem key={r} value={r} className="text-[13px]" disabled={setRole.isPending}>
                    {roleInfo[r].label}
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuRadioGroup>
            </>
          )}
          {roles.length > 0 && (transferable || removable) && <DropdownMenuSeparator />}
          {transferable && (
            <DropdownMenuItem className="text-[13px]" onSelect={() => setConfirm("transfer")}>
              <Crown /> Make primary owner
            </DropdownMenuItem>
          )}
          {removable && (
            <DropdownMenuItem variant="destructive" className="text-[13px]" onSelect={() => setConfirm("remove")}>
              <UserMinus /> Remove from group
            </DropdownMenuItem>
          )}
        </DropdownMenuContent>
      </DropdownMenu>

      <Confirm
        open={confirm === "remove"}
        onClose={close}
        title={`Remove ${who} from ${groupName}?`}
        action="Remove"
        destructive
        pending={remove.isPending}
        onConfirm={() =>
          remove.mutate(member.handle, {
            onSuccess: () => (toast.success(`Removed ${who}`), close()),
            onError: (e) => toast.error(e.message),
          })
        }
      >
        Their runners stop getting the group's tasks right away, and anything they're running goes back to the queue.
        {group.visibility === "private" ? " They won't see its projects any more." : ""} You can invite them back later.
      </Confirm>

      <Confirm
        open={confirm === "transfer"}
        onClose={close}
        title={`Make ${who} the primary owner?`}
        action="Make primary owner"
        pending={transfer.isPending}
        onConfirm={() =>
          transfer.mutate(member.handle, {
            onSuccess: () => (toast.success(`${who} is now the primary owner`), close()),
            onError: (e) => toast.error(e.message),
          })
        }
      >
        {who} will hold {groupName}: they can't be demoted or removed, and only they can hand it on. You stay an owner.
      </Confirm>
    </>
  )
}

function Confirm({
  open,
  onClose,
  title,
  action,
  destructive,
  pending,
  onConfirm,
  children,
}: {
  open: boolean
  onClose: () => void
  title: string
  action: string
  destructive?: boolean
  pending: boolean
  onConfirm: () => void
  children: React.ReactNode
}) {
  return (
    <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{children}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button type="button" variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="button" variant={destructive ? "destructive" : "default"} disabled={pending} onClick={onConfirm}>
            {action}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
