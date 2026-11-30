import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { api } from "./api"
import type { CreateTaskRequest, RepoChoice } from "./types"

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

// useViewer says whether someone is signed in (or in local dev mode).
export function useViewer() {
  const status = useAuthStatus()
  return { signedIn: !!(status.data?.signed_in || status.data?.dev), status }
}

export function useMe() {
  const { signedIn } = useViewer()
  return useQuery({ queryKey: keys.me, queryFn: api.me, retry: false, staleTime: 5 * 60_000, enabled: signedIn })
}

export function useGroup(handle: string) {
  return useQuery({ queryKey: ["group", handle], queryFn: () => api.group(handle), retry: false, enabled: handle !== "" })
}

export function useGroupMembers(handle: string) {
  return useQuery({ queryKey: ["group", handle, "members"], queryFn: () => api.groupMembers(handle), retry: false })
}

export function usePerson(handle: string, enabled = true) {
  return useQuery({ queryKey: ["person", handle], queryFn: () => api.person(handle), retry: false, enabled })
}

export function useExploreGroups(q: string) {
  return useQuery({ queryKey: ["explore", "groups", q], queryFn: () => api.exploreGroups(q), placeholderData: (p) => p })
}

export function useExplorePeople(q: string) {
  return useQuery({ queryKey: ["explore", "people", q], queryFn: () => api.explorePeople(q), placeholderData: (p) => p })
}

// useGroupMembership joins or leaves a group, and refreshes what depends on it.
export function useGroupMembership(handle: string) {
  const qc = useQueryClient()
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ["group", handle] })
    qc.invalidateQueries({ queryKey: keys.groups })
    qc.invalidateQueries({ queryKey: ["explore"] })
  }
  return {
    join: useMutation({ mutationFn: () => api.joinGroup(handle), onSuccess: refresh }),
    leave: useMutation({ mutationFn: () => api.leaveGroup(handle), onSuccess: refresh }),
  }
}

export function useUpdateGroup(handle: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (patch: Parameters<typeof api.updateGroup>[1]) => api.updateGroup(handle, patch),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["group", handle] })
      qc.invalidateQueries({ queryKey: keys.groups })
      qc.invalidateQueries({ queryKey: ["explore"] })
    },
  })
}

// Who can do what, mirroring the server's rules.
export const can = {
  addTasks: (role?: string) => ["owner", "maintainer", "member", "requester"].includes(role ?? ""),
  runTasks: (role?: string) => ["owner", "maintainer", "member", "contributor"].includes(role ?? ""),
  manage: (role?: string) => ["owner", "maintainer"].includes(role ?? ""),
}

export function useGroups() {
  const { signedIn } = useViewer()
  return useQuery({ queryKey: keys.groups, queryFn: api.groups, enabled: signedIn })
}

export function useProjects(owner?: string) {
  const { signedIn } = useViewer()
  return useQuery({ queryKey: keys.projects(owner), queryFn: () => api.projects(owner), enabled: signedIn || !!owner })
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
  const { signedIn } = useViewer()
  return useQuery({ queryKey: keys.myRunners, queryFn: api.myRunners, refetchInterval: 5000, enabled: signedIn })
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
    mutationFn: (v: { owner: string; name: string; repo?: RepoChoice }) => api.createProject(v.owner, v.name, v.repo),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["projects"] }),
  })
}

// GitHub: where the app is installed, a group's link to one, its repos.
export function useInstallations(enabled: boolean) {
  return useQuery({ queryKey: ["github", "installations"], queryFn: api.installations, enabled, retry: false })
}

export function useGroupRepos(group: string, enabled: boolean) {
  return useQuery({ queryKey: ["github", "repos", group], queryFn: () => api.groupRepos(group), enabled, retry: false, staleTime: 30_000 })
}

export function useLinkGitHub(group: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (installationID: number | null) =>
      installationID ? api.linkGitHub(group, installationID) : api.unlinkGitHub(group).then(() => undefined),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["group", group] })
      qc.invalidateQueries({ queryKey: ["github", "repos", group] })
    },
  })
}

export function useSetProjectRepo(owner: string, project: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (repo: RepoChoice) => api.setProjectRepo(owner, project, repo),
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
