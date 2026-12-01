import { createHash } from "node:crypto"
import { AGENTS, type Agent } from "./types"

// Runner names follow jove's handle rules: a-z, 0-9 and single hyphens, at
// most 39 characters (internal/naming).
const MAX_HANDLE = 39

// Projects are owner/name: the owner a handle, the name as jove's projectRE
// allows (internal/naming).
const PROJECT = /^[a-z0-9](?:[a-z0-9]|-[a-z0-9])*\/[a-z0-9](?:[a-z0-9._-]*[a-z0-9])?$/

export function validProject(p: unknown): p is string {
  return typeof p === "string" && p.length <= 140 && PROJECT.test(p)
}

// serverRunnerName is the runner part of a name the server reports as
// "user/runner".
export function serverRunnerName(name: string): string {
  return name.slice(name.indexOf("/") + 1)
}

export function validAgent(a: unknown): a is Agent {
  return typeof a === "string" && (AGENTS as readonly string[]).includes(a)
}

// runnerName names this computer's runner for a project: "aishas-macbook-
// alice-recipe-app". It differs from the name `jove runner start` picks by
// default (the host alone), so a runner started in a terminal keeps going.
// Starting a runner with a name that's taken replaces the old one, so names
// that don't fit are shortened with a hash of the whole.
export function runnerName(host: string, project: string): string {
  const shortHost = host.toLowerCase().split(".")[0] ?? ""
  const full = handleize(`${shortHost}-${project}`) || "runner"
  if (full.length <= MAX_HANDLE) return full
  const hash = createHash("sha256").update(full).digest("hex").slice(0, 6)
  return `${full.slice(0, MAX_HANDLE - hash.length - 1).replace(/-+$/, "")}-${hash}`
}

function handleize(s: string): string {
  return s
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
}
