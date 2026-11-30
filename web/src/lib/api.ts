import type { CreateTaskRequest, Group, Insights, Me, Project, Runner, Task, TaskDetail } from "./types"

const TOKEN_KEY = "jove.accessToken"

// The shared access token that unlocks a server until sign-in exists.
export const accessToken = {
  get: () => localStorage.getItem(TOKEN_KEY),
  set: (token: string) => localStorage.setItem(TOKEN_KEY, token),
  clear: () => localStorage.removeItem(TOKEN_KEY),
}

export class APIError extends Error {
  readonly status: number
  readonly code: string
  constructor(status: number, code: string, message: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

export function isAccessDenied(err: unknown): boolean {
  return err instanceof APIError && err.code === "access_denied"
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {}
  const token = accessToken.get()
  if (token) headers["Jove-Access-Token"] = token
  if (body !== undefined) headers["Content-Type"] = "application/json"

  let res: Response
  try {
    res = await fetch(path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) })
  } catch {
    throw new APIError(0, "unreachable", "Can't reach the jove server.")
  }
  if (res.status === 204) return undefined as T
  const data = await res.json().catch(() => null)
  if (!res.ok) {
    throw new APIError(res.status, data?.error?.code ?? "unknown", data?.error?.message ?? res.statusText)
  }
  return data as T
}

const enc = encodeURIComponent
const projectPath = (owner: string, project: string) => `/v1/projects/${enc(owner)}/${enc(project)}`

export const api = {
  me: () => request<Me>("GET", "/v1/me"),
  groups: () => request<Group[]>("GET", "/v1/groups"),
  createGroup: (handle: string, displayName?: string) =>
    request<Group>("POST", "/v1/groups", { handle, display_name: displayName || undefined }),
  projects: (owner?: string) => request<Project[]>("GET", owner ? `/v1/projects?owner=${enc(owner)}` : "/v1/projects"),
  createProject: (owner: string, name: string, repoURL?: string) =>
    request<Project>("POST", "/v1/projects", { owner, name, repo_url: repoURL || undefined }),
  tasks: (owner: string, project: string) => request<Task[]>("GET", `${projectPath(owner, project)}/tasks`),
  task: (owner: string, project: string, n: number) =>
    request<TaskDetail>("GET", `${projectPath(owner, project)}/tasks/${n}`),
  createTask: (owner: string, project: string, req: CreateTaskRequest) =>
    request<Task>("POST", `${projectPath(owner, project)}/tasks`, req),
  cancelTask: (owner: string, project: string, n: number) =>
    request<Task>("POST", `${projectPath(owner, project)}/tasks/${n}/cancel`),
  retryTask: (owner: string, project: string, n: number) =>
    request<Task>("POST", `${projectPath(owner, project)}/tasks/${n}/retry`),
  myRunners: () => request<Runner[]>("GET", "/v1/runners"),
  insights: (owner: string, project: string | undefined, days: number) => {
    const tz = -new Date().getTimezoneOffset()
    const path = project ? `/v1/insights/${enc(owner)}/${enc(project)}` : `/v1/insights/${enc(owner)}`
    return request<Insights>("GET", `${path}?days=${days}&tz=${tz}`)
  },
  projectRunners: (owner: string, project: string) =>
    request<Runner[]>("GET", `${projectPath(owner, project)}/runners`),
}
