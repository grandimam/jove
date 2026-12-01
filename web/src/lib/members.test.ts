import { describe, expect, it } from "vitest"
import { expiresIn, memberRules, ROLES } from "./members"
import type { Member, Role } from "./types"

const m = (handle: string, role: Role): Member => ({ handle, role, completed: 0, joined_at: "2026-12-01T00:00:00Z" })
const primary = "aisha"

describe("memberRules", () => {
  it("lets owners invite anyone but owners, and maintainers fewer", () => {
    expect(memberRules.invitable("owner")).toEqual(["maintainer", "member", "contributor", "requester"])
    expect(memberRules.invitable("maintainer")).toEqual(["member", "contributor", "requester"])
    for (const r of ["member", "contributor", "requester", "viewer", undefined]) expect(memberRules.invitable(r)).toEqual([])
  })

  it("keeps the primary owner an owner", () => {
    for (const viewer of ["owner", "maintainer"]) {
      expect(memberRules.assignable(viewer, m("aisha", "owner"), primary)).toEqual([])
      expect(memberRules.removable(viewer, m("aisha", "owner"), primary)).toBe(false)
    }
  })

  it("lets owners manage everyone else", () => {
    for (const role of ROLES) {
      expect(memberRules.assignable("owner", m("ben", role), primary)).toEqual(ROLES)
      expect(memberRules.removable("owner", m("ben", role), primary)).toBe(true)
    }
  })

  it("lets maintainers manage only members, contributors and requesters", () => {
    for (const role of ["member", "contributor", "requester"] as const) {
      expect(memberRules.assignable("maintainer", m("ben", role), primary)).toEqual(["member", "contributor", "requester"])
      expect(memberRules.removable("maintainer", m("ben", role), primary)).toBe(true)
    }
    for (const role of ["owner", "maintainer"] as const) {
      expect(memberRules.assignable("maintainer", m("ben", role), primary)).toEqual([])
      expect(memberRules.removable("maintainer", m("ben", role), primary)).toBe(false)
    }
  })

  it("gives everyone else no controls", () => {
    for (const viewer of ["member", "contributor", "requester", "viewer", undefined]) {
      expect(memberRules.assignable(viewer, m("ben", "requester"), primary)).toEqual([])
      expect(memberRules.removable(viewer, m("ben", "requester"), primary)).toBe(false)
    }
  })

  it("lets only the primary owner hand the group to another owner", () => {
    expect(memberRules.transferable("aisha", m("ben", "owner"), primary)).toBe(true)
    expect(memberRules.transferable("aisha", m("ben", "maintainer"), primary)).toBe(false)
    expect(memberRules.transferable("aisha", m("aisha", "owner"), primary)).toBe(false)
    expect(memberRules.transferable("ben", m("cy", "owner"), primary)).toBe(false)
    expect(memberRules.transferable(undefined, m("cy", "owner"), primary)).toBe(false)
  })
})

describe("expiresIn", () => {
  const now = Date.parse("2026-12-01T00:00:00Z")
  const at = (s: number) => new Date(now + s * 1000).toISOString()
  it("rounds to a readable unit", () => {
    expect(expiresIn(at(-1), now)).toBe("expired")
    expect(expiresIn(at(20), now)).toBe("in 1 minute")
    expect(expiresIn(at(45 * 60), now)).toBe("in 45 minutes")
    expect(expiresIn(at(3600), now)).toBe("in 1 hour")
    expect(expiresIn(at(30 * 3600), now)).toBe("in 30 hours")
    expect(expiresIn(at(7 * 86400), now)).toBe("in 7 days")
  })
})
