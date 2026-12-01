// Mirrors internal/api/types.go.

export type TaskStatus = "queued" | "running" | "review" | "done" | "failed" | "canceled"
export type Priority = "low" | "normal" | "high"
export type Outcome = "running" | "succeeded" | "failed" | "expired" | "released" | "canceled"
export type Role = "owner" | "maintainer" | "member" | "contributor" | "requester" | "viewer"

export interface Me {
  handle: string
  display_name?: string
  github_login?: string
  avatar_url?: string
}

export interface AuthStatus {
  configured: boolean
  signed_in: boolean
  dev: boolean
  landing: boolean
  app_slug?: string
  app_url?: string
  install_url?: string
}

export interface SetupManifest {
  action: string
  manifest: string
}

export interface Group {
  handle: string
  display_name?: string
  visibility: "private" | "public"
  join_policy: "invite" | "request" | "open"
  role: Role
  primary_owner: string
  description?: string
  members: number
  projects: number
  created_at: string
  github?: GitHubAccount
  people: Member[] // the first few members, owners first
  max_queued_per_requester: number // per person, per project; 0 = no limit
}

export interface Member {
  handle: string
  display_name?: string
  avatar_url?: string
  role: Role
  completed: number // tasks their runners finished for the group (full list only)
  joined_at: string
}

// GitHubAccount is a GitHub user or organization where the jove app is installed.
export interface GitHubAccount {
  installation_id: number
  account: string
  account_type: "User" | "Organization"
  repository_selection: "all" | "selected"
  manage_url: string
}

export interface Repo {
  full_name: string
  html_url: string
  private: boolean
  description?: string
  default_branch?: string
}

// RepoChoice connects an existing repository or creates a new one.
export type RepoChoice = { connect: string } | { create: { name: string; private: boolean; description?: string } }

export interface GroupCard {
  handle: string
  display_name?: string
  description?: string
  members: number
  projects: number
  open_tasks: number
  completed_7d: number
  runners_online: number
  role?: Role
  people: Member[]
  created_at: string
}

export interface Person {
  handle: string
  display_name?: string
  avatar_url?: string
  github_login?: string
  groups: string[]
  completed: number
  created_at: string
  profile?: Profile // on their profile page: the work you can see
}

// Profile is someone's work as you may see it: public groups, groups you're
// in, and (on your own profile) your own projects.
export interface Profile {
  completed: number
  prs_merged: number
  agents: string[]
  groups: { handle: string; display_name?: string; visibility: "public" | "private"; role: Role }[]
  projects: { project: string; visibility: "public" | "private" | "personal"; completed: number; last_at: string }[]
  recent: {
    project: string
    number: number
    title: string
    visibility: "public" | "private" | "personal"
    at: string
    pr?: PullRequest
  }[]
}

export interface Project {
  owner: string
  name: string
  repo_url?: string
  github_repo?: string
  created_at: string
  warning?: string
}

export interface Task {
  project: string
  number: number
  title: string
  spec?: string
  tags: string[]
  priority: Priority
  status: TaskStatus
  created_by: string
  created_at: string
  updated_at: string
  runner?: string
  attempts: number
  pr?: PullRequest // the pull request jove opened for the latest successful attempt
}

// PRState: "closed" means closed without merging (the task failed and can be
// retried); "failed" means jove couldn't open it, and error says why.
export type PRState = "opening" | "open" | "merged" | "closed" | "failed"

export interface PullRequest {
  number?: number
  url?: string
  branch?: string
  state: PRState
  error?: string
}

export interface Attempt {
  number: number
  runner: string
  outcome: Outcome
  started_at: string
  ended_at?: string
  summary?: string
  pr_url?: string
  error?: string
  diff?: string // the changes the agent made, as a unified diff (task detail only)
}

export interface TaskEvent {
  at: string
  actor: string
  runner?: string
  kind: string
}

export interface TaskDetail extends Task {
  attempt_log: Attempt[]
  history: TaskEvent[]
  comments: TaskComment[] // oldest first, change requests included
  can: TaskAbilities
}

// A change request is the feedback that sent a task in review back to the
// queue; the next attempt's agent gets it.
export type CommentKind = "comment" | "change_request"

export interface TaskComment {
  id: number
  author: string
  author_avatar_url?: string
  kind: CommentKind
  body: string // markdown
  attempt?: number // change requests: the attempt whose work they asked to change
  created_at: string
  edited_at?: string
}

// TaskAbilities says what the viewer may do with a task. Authors may also
// edit (while they can comment) and delete their own comments.
export interface TaskAbilities {
  comment: boolean
  review: boolean // approve or request changes while the task is in review
  moderate: boolean // delete anyone's comment
}

export interface Runner {
  name: string
  agent: string
  projects?: string[]
  online: boolean
  last_seen_at?: string
  current?: string
  created_at: string
  tags: string[] // a runner with tags takes only tasks sharing one (plus untagged ones, if include_untagged)
  include_untagged: boolean
  max_tasks_per_day?: number // daily caps: only shown to the runner's owner
  max_agent_minutes_per_day?: number
  capped_until?: string // resting at a daily cap until then
  capped_by?: "tasks" | "agent_time"
  // How the runner confines its agent to each task. Public groups' tasks go
  // only to runners with a sandbox, or started with --unsafe-no-sandbox.
  sandbox?: "none" | "seatbelt" | "bubblewrap"
  unsafe_no_sandbox?: boolean
}

export interface InsightTotals {
  created: number
  claimed: number
  completed: number
  failed: number
  expired: number
  released: number
  open_now: number
  runners: number
  runners_online: number
  agent_time_ms: number
  avg_completion_ms: number
  avg_wait_ms: number
}

export interface PersonStats {
  handle: string
  runners: number
  claimed: number
  completed: number
  failed: number
  expired: number
  released: number
  agent_time_ms: number
  requested: number
}

export interface RunnerStats {
  name: string
  agent: string
  online: boolean
  last_seen_at?: string
  claimed: number
  completed: number
  failed: number
  expired: number
  released: number
  running: number
  agent_time_ms: number
}

export interface ProjectStats {
  project: string
  created: number
  completed: number
  failed: number
  open: number
}

export interface DayStats {
  day: string
  created: number
  completed: number
  failed: number
}

export interface Insights {
  from: string
  to: string
  days: number
  totals: InsightTotals
  people: PersonStats[]
  runners: RunnerStats[]
  projects: ProjectStats[]
  daily: DayStats[]
}

export interface CreateTaskRequest {
  title: string
  spec?: string
  tags?: string[]
  priority?: Priority
}

export type MemberRole = Exclude<Role, "viewer">
export type InviteRole = Exclude<MemberRole, "owner">

// Invite is a link that lets people join a group with a role. Its code and
// url come back only when it's made; the server keeps just a hash.
export interface Invite {
  id: number
  group: string
  role: InviteRole
  created_by: string
  created_at: string
  expires_at: string
  max_uses?: number // absent: no limit
  uses: number
  code?: string
  url?: string
}

export interface CreateInviteRequest {
  role: InviteRole
  expires_in?: number // seconds; default 7 days
  max_uses?: number // 0 or absent: no limit
}

// InvitePreview is what an invite link shows before it's accepted.
export interface InvitePreview {
  group: string
  display_name?: string
  description?: string
  visibility: "private" | "public"
  members: number
  people: Member[]
  role: InviteRole
  invited_by: Member
  expires_at: string
  current_role?: MemberRole // set when the viewer is already in the group
}
