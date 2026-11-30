import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { api } from "./api"
import type { CreateTaskRequest } from "./types"

// Boards refresh this often. Polling is plenty at this scale; the API can
// grow a push channel later.
export const POLL_MS = 2000

export const keys = {
  auth: ["auth"] as const,
  me: ["me"] as const,
  groups: ["groups"] as const,
  projects: (owner = "") => ["projects", owner] as const,
  tasks: (owner: string, project: string) => ["tasks", owner, project] as const,
  task: (owner: string, project: string, n: number) => ["task", owner, project, n] as const,
  runners: (owner: string, project: string) => ["runners", owner, project] as const,
  myRunners: ["my-runners"] as const,
  insights: (owner: string, project: string, days: number) => ["insights", owner, project, days] as const,
}

export function useAuthStatus() {
  return useQuery({ queryKey: keys.auth, queryFn: api.authStatus, retry: 1, staleTime: Infinity })
}

export function useMe() {
  return useQuery({ queryKey: keys.me, queryFn: api.me, retry: false, staleTime: 5 * 60_000 })
}

export function useGroups() {
  return useQuery({ queryKey: keys.groups, queryFn: api.groups })
}

export function useProjects(owner?: string) {
  return useQuery({ queryKey: keys.projects(owner), queryFn: () => api.projects(owner) })
}

export function useTasks(owner: string, project: string) {
  return useQuery({
    queryKey: keys.tasks(owner, project),
    queryFn: () => api.tasks(owner, project),
    refetchInterval: POLL_MS,
  })
}

export function useProjectRunners(owner: string, project: string) {
  return useQuery({
    queryKey: keys.runners(owner, project),
    queryFn: () => api.projectRunners(owner, project),
    refetchInterval: POLL_MS,
  })
}

export function useMyRunners() {
  return useQuery({ queryKey: keys.myRunners, queryFn: api.myRunners, refetchInterval: 5000 })
}

export function useInsights(owner: string, project: string | undefined, days: number) {
  return useQuery({
    queryKey: keys.insights(owner, project ?? "", days),
    queryFn: () => api.insights(owner, project, days),
    refetchInterval: 30_000,
    placeholderData: (prev) => prev, // keep the old numbers on screen while a new range loads
  })
}

export function useTask(owner: string, project: string, n: number | undefined) {
  return useQuery({
    queryKey: keys.task(owner, project, n ?? 0),
    queryFn: () => api.task(owner, project, n!),
    enabled: n !== undefined,
    refetchInterval: POLL_MS,
  })
}

export function useCreateGroup() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (v: { handle: string; displayName?: string }) => api.createGroup(v.handle, v.displayName),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.groups }),
  })
}

export function useCreateProject() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (v: { owner: string; name: string; repoURL?: string }) => api.createProject(v.owner, v.name, v.repoURL),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["projects"] }),
  })
}

export function useCreateTask(owner: string, project: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (req: CreateTaskRequest) => api.createTask(owner, project, req),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.tasks(owner, project) }),
  })
}

// useTaskAction cancels or retries a task.
export function useTaskAction(owner: string, project: string, action: "cancel" | "retry") {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (n: number) => (action === "cancel" ? api.cancelTask : api.retryTask)(owner, project, n),
    onSuccess: (t) => {
      qc.invalidateQueries({ queryKey: keys.tasks(owner, project) })
      qc.invalidateQueries({ queryKey: keys.task(owner, project, t.number) })
    },
  })
}
