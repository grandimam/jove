import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { api } from "./api"
import { keys } from "./queries"
import type { CreateInviteRequest, InviteRole, Member, MemberRole } from "./types"

// Roles, most privileged first.
export const ROLES: MemberRole[] = ["owner", "maintainer", "member", "contributor", "requester"]

// roleInfo describes each role: a label, a line for pickers, and what the
// role lets you do, for invites ("You'll …").
export const roleInfo: Record<MemberRole, { label: string; blurb: string; you: string }> = {
  owner: { label: "Owner", blurb: "Everything, including settings and who's in the group", you: "run the group" },
  maintainer: { label: "Maintainer", blurb: "Manages projects, tasks and members", you: "manage projects, tasks and members" },
  member: { label: "Member", blurb: "Adds tasks and runs them", you: "add tasks and run them with your own agent" },
  contributor: { label: "Contributor", blurb: "Runs tasks with their own agent", you: "run the group's tasks with your own agent" },
  requester: { label: "Requester", blurb: "Adds tasks without running them", you: "add tasks for others' agents to run" },
}

// outranks says whether role a is higher than b, as accepting an invite
// decides it.
export function outranks(a: MemberRole, b: MemberRole): boolean {
  return ROLES.indexOf(a) < ROLES.indexOf(b)
}

// aRole reads a role in a sentence: "an owner", "a member".
export function aRole(role: MemberRole): string {
  return (role === "owner" ? "an " : "a ") + role
}

const LOWER: MemberRole[] = ["member", "contributor", "requester"]

// Who may do what to whom, mirroring internal/store/members.go. The server
// has the final say; these only decide which controls to show.
export const memberRules = {
  // invitable lists the roles someone with `role` can hand out in invites.
  invitable(role?: string): InviteRole[] {
    if (role === "owner") return ["maintainer", "member", "contributor", "requester"]
    if (role === "maintainer") return ["member", "contributor", "requester"]
    return []
  },

  // assignable lists the roles `viewer` may give `target`; empty if none.
  // The primary owner stays an owner, and maintainers only move people
  // among member, contributor and requester.
  assignable(viewer: string | undefined, target: Member, primaryOwner: string): MemberRole[] {
    if (target.handle === primaryOwner) return []
    if (viewer === "owner") return ROLES
    if (viewer === "maintainer" && LOWER.includes(target.role as MemberRole)) return LOWER
    return []
  },

  // removable says whether `viewer` may take `target` out of the group.
  removable(viewer: string | undefined, target: Member, primaryOwner: string): boolean {
    if (target.handle === primaryOwner) return false
    return viewer === "owner" || (viewer === "maintainer" && LOWER.includes(target.role as MemberRole))
  },

  // transferable says whether `me` may hand the group on to `target`: only
  // the primary owner can, and only to another owner.
  transferable(me: string | undefined, target: Member, primaryOwner: string): boolean {
    return !!me && me === primaryOwner && target.handle !== me && target.role === "owner"
  },
}

// Invite lifetimes on offer, in seconds.
export const EXPIRY_CHOICES = [
  { label: "1 day", seconds: 86_400 },
  { label: "7 days", seconds: 7 * 86_400 },
  { label: "30 days", seconds: 30 * 86_400 },
]

// expiresIn says how long until iso, roughly: "in 6 days", "in 3 hours".
export function expiresIn(iso: string, now = Date.now()): string {
  const s = (Date.parse(iso) - now) / 1000
  const say = (n: number, unit: string) => `in ${n} ${unit}${n === 1 ? "" : "s"}`
  if (s <= 0) return "expired"
  if (s < 3600) return say(Math.max(1, Math.round(s / 60)), "minute")
  if (s < 2 * 86400) return say(Math.round(s / 3600), "hour")
  return say(Math.round(s / 86400), "day")
}

const invitesKey = (group: string) => ["group", group, "invites"] as const

export function useInvites(group: string, enabled: boolean) {
  return useQuery({ queryKey: invitesKey(group), queryFn: () => api.invites(group), enabled, retry: false })
}

export function useCreateInvite(group: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (req: CreateInviteRequest) => api.createInvite(group, req),
    onSuccess: () => qc.invalidateQueries({ queryKey: invitesKey(group) }),
  })
}

export function useRevokeInvite(group: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => api.revokeInvite(group, id),
    onSuccess: () => qc.invalidateQueries({ queryKey: invitesKey(group) }),
  })
}

export function useInvitePreview(code: string) {
  return useQuery({ queryKey: ["invite", code], queryFn: () => api.invite(code), retry: false })
}

export function useAcceptInvite(code: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => api.acceptInvite(code),
    onSuccess: (g) => {
      qc.invalidateQueries({ queryKey: ["invite", code] })
      qc.invalidateQueries({ queryKey: ["group", g.handle] })
      qc.invalidateQueries({ queryKey: keys.groups })
      qc.invalidateQueries({ queryKey: ["projects"] })
      qc.invalidateQueries({ queryKey: ["explore"] })
    },
  })
}

// useMemberActions changes roles, removes people and hands the group on,
// refreshing the group, its members and invites afterwards.
export function useMemberActions(group: string) {
  const qc = useQueryClient()
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ["group", group] })
    qc.invalidateQueries({ queryKey: keys.groups })
    qc.invalidateQueries({ queryKey: ["explore"] })
  }
  return {
    setRole: useMutation({
      mutationFn: (v: { handle: string; role: MemberRole }) => api.setMemberRole(group, v.handle, v.role),
      onSuccess: refresh,
    }),
    remove: useMutation({ mutationFn: (handle: string) => api.removeMember(group, handle), onSuccess: refresh }),
    transfer: useMutation({ mutationFn: (handle: string) => api.transferGroup(group, handle), onSuccess: refresh }),
  }
}
