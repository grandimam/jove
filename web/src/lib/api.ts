import type {
  AuthStatus,
  CreateInviteRequest,
  CreateTaskRequest,
  GitHubAccount,
  Group,
  GroupCard,
  Insights,
  Invite,
  InvitePreview,
  Me,
  Member,
  Person,
  Project,
  Repo,
  RepoChoice,
  Runner,
  SetupManifest,
  Task,
  TaskDetail,
} from "./types"

export class APIError extends Error {
  readonly status: number
  readonly code: string
  constructor(status: number, code: string, message: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

export function isSignedOut(err: unknown): boolean {
  return err instanceof APIError && err.code === "signin_required"
}

export async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  // The session cookie rides along (same origin). The header proves the
  // request came from this app, not another site (CSRF).
  const headers: Record<string, string> = { "X-Jove-Client": "web" }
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
  authStatus: () => request<AuthStatus>("GET", "/v1/auth/status"),
  logout: () => request<void>("POST", "/auth/logout"),
  setupVerify: (code: string) => request<void>("POST", "/v1/setup/verify", { code }),
  setupManifest: (name: string, org: string) => request<SetupManifest>("POST", "/v1/setup/manifest", { name, org: org || undefined }),
  deviceInfo: (code: string) => request<{ client: string }>("GET", `/v1/auth/device/${enc(code)}`),
  deviceDecide: (code: string, approve: boolean) =>
    request<void>("POST", `/v1/auth/device/${enc(code)}/${approve ? "approve" : "deny"}`),

  me: () => request<Me>("GET", "/v1/me"),
  groups: () => request<Group[]>("GET", "/v1/groups"),
  group: (handle: string) => request<Group>("GET", `/v1/groups/${enc(handle)}`),
  groupMembers: (handle: string) => request<Member[]>("GET", `/v1/groups/${enc(handle)}/members`),
  updateGroup: (
    handle: string,
    patch: { description?: string; visibility?: "public" | "private"; display_name?: string; max_queued_per_requester?: number },
  ) =>
    request<Group>("PATCH", `/v1/groups/${enc(handle)}`, patch),
  joinGroup: (handle: string) => request<Group>("POST", `/v1/groups/${enc(handle)}/join`),
  leaveGroup: (handle: string) => request<void>("POST", `/v1/groups/${enc(handle)}/leave`),
  exploreGroups: (q: string) => request<GroupCard[]>("GET", `/v1/explore/groups?q=${enc(q)}`),
  explorePeople: (q: string) => request<Person[]>("GET", `/v1/explore/people?q=${enc(q)}`),
  person: (handle: string) => request<Person>("GET", `/v1/people/${enc(handle)}`),
  createGroup: (handle: string, displayName?: string) =>
    request<Group>("POST", "/v1/groups", { handle, display_name: displayName || undefined }),
  projects: (owner?: string) => request<Project[]>("GET", owner ? `/v1/projects?owner=${enc(owner)}` : "/v1/projects"),
  createProject: (owner: string, name: string, repo?: RepoChoice) => request<Project>("POST", "/v1/projects", { owner, name, repo }),
  setProjectRepo: (owner: string, project: string, repo: RepoChoice) =>
    request<Project>("PUT", `/v1/projects/${enc(owner)}/${enc(project)}/repo`, repo),
  installations: () => request<GitHubAccount[]>("GET", "/v1/github/installations"),
  linkGitHub: (group: string, installationID: number) =>
    request<Group>("PUT", `/v1/groups/${enc(group)}/github`, { installation_id: installationID }),
  unlinkGitHub: (group: string) => request<void>("DELETE", `/v1/groups/${enc(group)}/github`),
  groupRepos: (group: string) => request<Repo[]>("GET", `/v1/groups/${enc(group)}/github/repos`),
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

  // Members: invite links, roles, removal, handing a group on.
  invites: (group: string) => request<Invite[]>("GET", `/v1/groups/${enc(group)}/invites`),
  createInvite: (group: string, req: CreateInviteRequest) => request<Invite>("POST", `/v1/groups/${enc(group)}/invites`, req),
  revokeInvite: (group: string, id: number) => request<void>("DELETE", `/v1/groups/${enc(group)}/invites/${id}`),
  invite: (code: string) => request<InvitePreview>("GET", `/v1/invites/${enc(code)}`),
  acceptInvite: (code: string) => request<Group>("POST", `/v1/invites/${enc(code)}/accept`),
  setMemberRole: (group: string, handle: string, role: string) =>
    request<Member>("PATCH", `/v1/groups/${enc(group)}/members/${enc(handle)}`, { role }),
  removeMember: (group: string, handle: string) => request<void>("DELETE", `/v1/groups/${enc(group)}/members/${enc(handle)}`),
  transferGroup: (group: string, handle: string) => request<Group>("PUT", `/v1/groups/${enc(group)}/primary-owner`, { handle }),
}
