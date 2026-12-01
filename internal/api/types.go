// Package api defines the JSON types exchanged between the jove server and
// its clients (the CLI today; runners and the web board later).
package api

import (
	"strconv"
	"strings"
	"time"
)

// Task statuses. A task moves queued → running → review → done; it can also
// end failed or canceled.
const (
	StatusQueued   = "queued"
	StatusRunning  = "running"
	StatusReview   = "review"
	StatusDone     = "done"
	StatusFailed   = "failed"
	StatusCanceled = "canceled"
)

var Statuses = []string{StatusQueued, StatusRunning, StatusReview, StatusDone, StatusFailed, StatusCanceled}

const (
	PriorityLow    = "low"
	PriorityNormal = "normal"
	PriorityHigh   = "high"
)

var Priorities = []string{PriorityLow, PriorityNormal, PriorityHigh}

// Attempt outcomes. Each claim of a task by a runner is one attempt.
const (
	OutcomeRunning   = "running"
	OutcomeSucceeded = "succeeded"
	OutcomeFailed    = "failed"
	OutcomeExpired   = "expired"  // the runner stopped heartbeating
	OutcomeReleased  = "released" // the runner handed the task back
	OutcomeCanceled  = "canceled" // someone canceled the task mid-run
)

// AuthStatus tells the web app what to show: setup, sign-in, or the app.
type AuthStatus struct {
	Configured bool   `json:"configured"` // a GitHub App is connected
	SignedIn   bool   `json:"signed_in"`
	Dev        bool   `json:"dev"`     // local dev mode: everyone is one user
	Landing    bool   `json:"landing"` // show the product's landing page to signed-out visitors
	AppSlug    string `json:"app_slug,omitempty"`
	AppURL     string `json:"app_url,omitempty"`
	InstallURL string `json:"install_url,omitempty"`
}

type SetupVerifyRequest struct {
	Code string `json:"code"`
}

type SetupManifestRequest struct {
	Name string `json:"name"`          // the GitHub App's name; unique across GitHub
	Org  string `json:"org,omitempty"` // create it under this organization
}

// SetupManifest is a form for the browser to post to GitHub.
type SetupManifest struct {
	Action   string `json:"action"`
	Manifest string `json:"manifest"`
}

// DeviceStart begins `jove login`.
type DeviceStart struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"` // seconds
	Interval                int    `json:"interval"`   // seconds between polls
}

type DeviceStartRequest struct {
	Client string `json:"client"` // e.g. "jove CLI on aisha-macbook"
}

type DeviceTokenRequest struct {
	DeviceCode string `json:"device_code"`
}

type DeviceToken struct {
	Token  string `json:"token"`
	Handle string `json:"handle"`
}

type DeviceInfo struct {
	Client string `json:"client"`
}

// Group roles, from most to least privileged.
const (
	RoleOwner       = "owner"
	RoleMaintainer  = "maintainer"
	RoleMember      = "member"
	RoleContributor = "contributor" // runs tasks, can't add them
	RoleRequester   = "requester"   // adds tasks, doesn't run them
	RoleViewer      = "viewer"      // not a member: can see a public group, read-only
)

// Me is the person making the request.
type Me struct {
	Handle      string `json:"handle"`
	DisplayName string `json:"display_name,omitempty"`
	GitHubLogin string `json:"github_login,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
}

type Group struct {
	Handle       string    `json:"handle"`
	DisplayName  string    `json:"display_name,omitempty"`
	Visibility   string    `json:"visibility"`
	JoinPolicy   string    `json:"join_policy"`
	Role         string    `json:"role"`          // the caller's role in the group
	PrimaryOwner string    `json:"primary_owner"` // who created it, unless they handed it on
	Description  string    `json:"description,omitempty"`
	Members      int       `json:"members"`
	Projects     int       `json:"projects"`
	// GitHub is where the group's repositories live, once an owner links it.
	GitHub *GitHubAccount `json:"github,omitempty"`
	// People is the first few members, owners first, for a glance at who's in it.
	People []Member `json:"people"`
	CreatedAt    time.Time `json:"created_at"`
	// MaxQueuedPerRequester limits how many tasks one person may have queued
	// at once in each of the group's projects; 0 means no limit.
	MaxQueuedPerRequester int `json:"max_queued_per_requester"`
}

type Project struct {
	Owner      string    `json:"owner"`
	Name       string    `json:"name"`
	RepoURL    string    `json:"repo_url,omitempty"`
	GitHubRepo string    `json:"github_repo,omitempty"` // owner/name, once connected through the GitHub App
	CreatedAt  time.Time `json:"created_at"`
	Warning    string    `json:"warning,omitempty"` // something the person should know about the last change
}

// GitHubAccount is a GitHub user or organization where the jove GitHub App
// is installed.
type GitHubAccount struct {
	InstallationID      int64  `json:"installation_id"`
	Account             string `json:"account"`
	AccountType         string `json:"account_type"`         // "User" or "Organization"
	RepositorySelection string `json:"repository_selection"` // "all" or "selected"
	ManageURL           string `json:"manage_url"`           // where to change which repos it can reach
}

type LinkGitHubRequest struct {
	InstallationID int64 `json:"installation_id"`
}

// Repo is a GitHub repository a project can use.
type Repo struct {
	FullName      string `json:"full_name"`
	HTMLURL       string `json:"html_url"`
	Private       bool   `json:"private"`
	Description   string `json:"description,omitempty"`
	DefaultBranch string `json:"default_branch,omitempty"`
}

// ProjectRepoRequest connects a project to an existing repository, or
// creates a new one, in the group's linked GitHub account.
type ProjectRepoRequest struct {
	Connect string          `json:"connect,omitempty"` // owner/name
	Create  *NewRepoRequest `json:"create,omitempty"`
}

type NewRepoRequest struct {
	Name        string `json:"name"`
	Private     bool   `json:"private"`
	Description string `json:"description,omitempty"`
}

// Ref returns "owner/name".
func (p Project) Ref() string { return p.Owner + "/" + p.Name }

type Task struct {
	Project   string    `json:"project"` // "owner/name"
	Number    int64     `json:"number"`
	Title     string    `json:"title"`
	Spec      string    `json:"spec,omitempty"` // omitted from task lists
	Tags      []string  `json:"tags"`
	Priority  string    `json:"priority"`
	Status    string    `json:"status"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Runner    string    `json:"runner,omitempty"` // "user/runner" while running
	Attempts  int       `json:"attempts"`
	// PR is the pull request jove opened for the task's latest successful
	// attempt, once the project has a repository.
	PR *PullRequest `json:"pr,omitempty"`
}

// Pull request states.
const (
	PROpening = "opening" // jove is creating the branch and the pull request
	PROpen    = "open"
	PRMerged  = "merged" // the task is done
	PRClosed  = "closed" // closed without merging; the task failed and can be retried
	PRFailed  = "failed" // jove couldn't open it; Error says why
)

// PullRequest is the pull request jove opened on GitHub for a task.
type PullRequest struct {
	Number int    `json:"number,omitempty"`
	URL    string `json:"url,omitempty"`
	Branch string `json:"branch,omitempty"`
	State  string `json:"state"`
	Error  string `json:"error,omitempty"`
}

// Ref returns "owner/name#number".
func (t Task) Ref() string { return t.Project + "#" + strconv.FormatInt(t.Number, 10) }

type Event struct {
	At     time.Time `json:"at"`
	Actor  string    `json:"actor"`            // "" when jove itself acted
	Runner string    `json:"runner,omitempty"` // "user/runner" for runner actions
	Kind   string    `json:"kind"`
}

type Attempt struct {
	Number    int        `json:"number"`
	Runner    string     `json:"runner"`
	Outcome   string     `json:"outcome"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Summary   string     `json:"summary,omitempty"`
	PRURL     string     `json:"pr_url,omitempty"`
	Error     string     `json:"error,omitempty"`
	Diff      string     `json:"diff,omitempty"` // the changes the agent made, as a unified diff
	// DiffTruncated says Diff is only the start (MaxDiffBytes, cut at a line
	// break); the pull request has all of it.
	DiffTruncated bool `json:"diff_truncated,omitempty"`
}

// MaxDiffBytes is how much of an attempt's diff jove keeps and shows.
const MaxDiffBytes = 512 << 10

type TaskDetail struct {
	Task
	AttemptLog []Attempt `json:"attempt_log"`
	History    []Event   `json:"history"`
	// Comments is the task's discussion, oldest first, change requests included.
	Comments []TaskComment `json:"comments"`
	// Can says what the caller may do with the task.
	Can TaskAbilities `json:"can"`
}

// Comment kinds.
const (
	CommentNote          = "comment"
	CommentChangeRequest = "change_request" // feedback that sent a task in review back to the queue
)

// MaxCommentLen is the longest comment body, in characters.
const MaxCommentLen = 10000

// TaskComment is a comment on a task, in markdown.
type TaskComment struct {
	ID              int64      `json:"id"`
	Author          string     `json:"author"` // handle
	AuthorAvatarURL string     `json:"author_avatar_url,omitempty"`
	Kind            string     `json:"kind"` // see the Comment* constants
	Body            string     `json:"body"`
	Attempt         int        `json:"attempt,omitempty"` // change requests: the attempt whose work they asked to change
	CreatedAt       time.Time  `json:"created_at"`
	EditedAt        *time.Time `json:"edited_at,omitempty"`
}

// TaskAbilities says what the caller may do with a task, so clients show
// only actions that will work. Authors may also edit (while they can still
// comment) and delete their own comments.
type TaskAbilities struct {
	Comment  bool `json:"comment"`  // add comments
	Review   bool `json:"review"`   // approve or request changes while the task is in review
	Moderate bool `json:"moderate"` // delete anyone's comment
}

// CommentRequest adds or edits a comment, or carries the feedback of a
// change request.
type CommentRequest struct {
	Body string `json:"body"`
}

type Runner struct {
	Name       string     `json:"name"` // "user/runner"
	Agent      string     `json:"agent"`
	Projects   []string   `json:"projects,omitempty"` // only shown to the runner's owner
	Online     bool       `json:"online"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
	Current    string     `json:"current,omitempty"` // task ref it's working on
	CreatedAt  time.Time  `json:"created_at"`

	// Tags limit the runner to tasks with at least one of them (and to
	// untagged tasks, if IncludeUntagged). A runner without tags takes any task.
	Tags            []string `json:"tags"`
	IncludeUntagged bool     `json:"include_untagged"`
	// The runner's daily caps over a rolling 24 hours; 0 means none. Only
	// shown to the runner's owner.
	MaxTasksPerDay        int `json:"max_tasks_per_day,omitempty"`
	MaxAgentMinutesPerDay int `json:"max_agent_minutes_per_day,omitempty"`
	// CappedUntil is set while the runner is at a daily cap: it gets no tasks
	// until then. CappedBy says which cap (CapTasks or CapAgentTime).
	CappedUntil *time.Time `json:"capped_until,omitempty"`
	CappedBy    string     `json:"capped_by,omitempty"`

	// Sandbox is how the runner confines its agent to each task: SandboxNone,
	// SandboxSeatbelt or SandboxBubblewrap. Runners that registered before
	// runners reported it count as SandboxNone.
	Sandbox string `json:"sandbox"`
	// UnsafeNoSandbox is set when a runner without a sandbox was started
	// with --unsafe-no-sandbox, so it takes public groups' tasks anyway.
	UnsafeNoSandbox bool `json:"unsafe_no_sandbox,omitempty"`
}

// The daily caps a runner can be at.
const (
	CapTasks     = "tasks"      // MaxTasksPerDay
	CapAgentTime = "agent_time" // MaxAgentMinutesPerDay
)

// How a runner confines its agent (Runner.Sandbox). A task in a public group
// goes only to a runner with a sandbox, or to one started with
// --unsafe-no-sandbox.
const (
	SandboxNone       = "none"       // the agent runs as the member, with only its own restrictions
	SandboxSeatbelt   = "seatbelt"   // macOS sandbox-exec
	SandboxBubblewrap = "bubblewrap" // Linux bwrap
)

type RegisterRunnerRequest struct {
	Name     string   `json:"name"`
	Agent    string   `json:"agent"`
	Projects []string `json:"projects"` // "owner/name"

	// Tags, if any, limit the runner to tasks with at least one of them.
	Tags []string `json:"tags,omitempty"`
	// IncludeUntagged says whether a runner with tags also takes tasks that
	// have none. Unset means true: an untagged task needs nothing special.
	IncludeUntagged *bool `json:"include_untagged,omitempty"`
	// Daily caps over a rolling 24 hours, counted from the attempts this
	// runner started; 0 means no cap.
	MaxTasksPerDay        int `json:"max_tasks_per_day,omitempty"`
	MaxAgentMinutesPerDay int `json:"max_agent_minutes_per_day,omitempty"`

	// Sandbox is the runner's sandbox (SandboxNone, SandboxSeatbelt or
	// SandboxBubblewrap). Empty means SandboxNone, as from an older runner.
	Sandbox string `json:"sandbox,omitempty"`
	// UnsafeNoSandbox says a runner without a sandbox should get public
	// groups' tasks anyway. A runner with a sandbox leaves it unset.
	UnsafeNoSandbox bool `json:"unsafe_no_sandbox,omitempty"`
}

type RegisterRunnerResponse struct {
	Runner Runner `json:"runner"`
	Token  string `json:"token"` // shown once; the server keeps only a hash
}

// Insights summarizes a group's (or one project's) work over a time range.
type Insights struct {
	From     time.Time      `json:"from"`
	To       time.Time      `json:"to"`
	Days     int            `json:"days"`
	Totals   InsightTotals  `json:"totals"`
	People   []PersonStats  `json:"people"`
	Runners  []RunnerStats  `json:"runners"`
	Projects []ProjectStats `json:"projects"`
	Daily    []DayStats     `json:"daily"`
}

type InsightTotals struct {
	Created         int   `json:"created"`
	Claimed         int   `json:"claimed"`   // attempts started
	Completed       int   `json:"completed"` // attempts that succeeded
	Failed          int   `json:"failed"`
	Expired         int   `json:"expired"`
	Released        int   `json:"released"`
	OpenNow         int   `json:"open_now"` // queued, running or in review right now
	Runners         int   `json:"runners"`  // runners serving these projects
	RunnersOnline   int   `json:"runners_online"`
	AgentTimeMS     int64 `json:"agent_time_ms"`     // time runners spent on attempts
	AvgCompletionMS int64 `json:"avg_completion_ms"` // mean length of a successful attempt
	AvgWaitMS       int64 `json:"avg_wait_ms"`       // mean time from queued to first pickup
}

// PersonStats is one member's contribution: the work their runners did and
// the tasks they asked for.
type PersonStats struct {
	Handle      string `json:"handle"`
	Runners     int    `json:"runners"`
	Claimed     int    `json:"claimed"`
	Completed   int    `json:"completed"`
	Failed      int    `json:"failed"`
	Expired     int    `json:"expired"`
	Released    int    `json:"released"`
	AgentTimeMS int64  `json:"agent_time_ms"`
	Requested   int    `json:"requested"`
}

type RunnerStats struct {
	Name        string     `json:"name"`
	Agent       string     `json:"agent"`
	Online      bool       `json:"online"`
	LastSeenAt  *time.Time `json:"last_seen_at,omitempty"`
	Claimed     int        `json:"claimed"`
	Completed   int        `json:"completed"`
	Failed      int        `json:"failed"`
	Expired     int        `json:"expired"`
	Released    int        `json:"released"`
	Running     int        `json:"running"`
	AgentTimeMS int64      `json:"agent_time_ms"`
}

type ProjectStats struct {
	Project   string `json:"project"`
	Created   int    `json:"created"`
	Completed int    `json:"completed"`
	Failed    int    `json:"failed"`
	Open      int    `json:"open"`
}

type DayStats struct {
	Day       string `json:"day"` // YYYY-MM-DD in the requested time zone
	Created   int    `json:"created"`
	Completed int    `json:"completed"`
	Failed    int    `json:"failed"`
}

// Claim is a task handed to a runner. The runner must heartbeat at least
// every HeartbeatEveryMS or lose the task when the lease runs out.
type Claim struct {
	AttemptID        int64     `json:"attempt_id"`
	Attempt          int       `json:"attempt"` // 1 for the first try
	Task             Task      `json:"task"`
	LeaseExpiresAt   time.Time `json:"lease_expires_at"`
	LeaseMS          int64     `json:"lease_ms"`
	HeartbeatEveryMS int64     `json:"heartbeat_every_ms"`
	// Repo is set when the task's project has a repository: what the runner
	// needs to clone it. Runners only ever get read access.
	Repo *RepoAccess `json:"repo,omitempty"`
	// Feedback is what reviewers asked to change about the task's last
	// reviewed attempt (the latest one that succeeded), oldest first: the
	// change requests made since then. Empty on a first attempt or when
	// nobody requested changes. The agent should address it.
	Feedback []TaskComment `json:"feedback,omitempty"`
	// Public is set when the task's project belongs to a public group, where
	// anyone who joins can write tasks. A runner without a sandbox refuses
	// these unless it was started with --unsafe-no-sandbox.
	Public bool `json:"public,omitempty"`
}

// RepoAccess lets a runner clone one repository: a token that can only read
// that repository's contents, good for about an hour.
type RepoAccess struct {
	FullName      string    `json:"full_name"` // owner/name
	CloneURL      string    `json:"clone_url"` // https://github.com/owner/name.git
	DefaultBranch string    `json:"default_branch"`
	Token         string    `json:"token"` // contents: read, this repository only
	ExpiresAt     time.Time `json:"expires_at"`
}

// Changes is the work an agent did, as the runner found it in its clone:
// every file added, changed or deleted relative to BaseSHA. jove turns it
// into a commit and a pull request; runners never push.
type Changes struct {
	BaseSHA string       `json:"base_sha"` // the commit the runner cloned
	Files   []FileChange `json:"files"`
	Diff    string       `json:"diff"` // unified diff of the same changes, for review in jove
}

// FileChange is one file in Changes. Mode is git's: "100644" for a file,
// "100755" for an executable, or "120000" for a symbolic link, whose Content
// is its target (see LinkProblem). Nested repositories (160000) can't be
// sent.
type FileChange struct {
	Path    string `json:"path"`              // slash-separated, relative to the repository root
	Mode    string `json:"mode,omitempty"`    // "100644", "100755" or "120000"; empty when Deleted
	Content string `json:"content,omitempty"` // the whole new file (or a link's target), base64
	Deleted bool   `json:"deleted,omitempty"`
}

// LinkProblem says what's wrong with a symbolic link at path (relative to
// the repository root) pointing at target, as a phrase like "points
// outside the repository", or returns "" if jove commits it. The target
// must be a relative path that, resolved from the link's directory, stays
// inside the repository and out of .git. It's resolved as written; jove
// doesn't follow other links on the way.
func LinkProblem(path, target string) string {
	switch {
	case target == "":
		return "has no target"
	case len(target) > 4096:
		return "has a target longer than 4096 bytes"
	case strings.ContainsAny(target, "\x00\\"):
		return "has a NUL or a backslash in its target"
	case strings.HasPrefix(target, "/"), len(target) >= 2 && target[1] == ':': // or C: on Windows
		return "points to an absolute path"
	}
	depth := strings.Count(path, "/") // how far below the root the link's directory is
	for _, part := range strings.Split(target, "/") {
		switch {
		case part == "" || part == ".":
		case part == "..":
			if depth--; depth < 0 {
				return "points outside the repository"
			}
		case strings.EqualFold(part, ".git"):
			return "points into .git"
		default:
			depth++
		}
	}
	return ""
}

// Limits on what a runner may send back.
const (
	MaxChangedFiles  = 1000
	MaxChangesBytes  = 20 << 20 // decoded file contents, all files together
	MaxCompleteBytes = 32 << 20 // the whole complete request, base64 and diff included
)

type Lease struct {
	ExpiresAt time.Time `json:"expires_at"`
}

type CompleteRequest struct {
	Summary string   `json:"summary,omitempty"`
	PRURL   string   `json:"pr_url,omitempty"` // sends the task to review
	Changes *Changes `json:"changes,omitempty"` // jove opens a pull request with them; sends the task to review
}

type FailRequest struct {
	Error string `json:"error"`
}

type ReleaseRequest struct {
	Reason string `json:"reason,omitempty"`
}

type CreateGroupRequest struct {
	Handle      string `json:"handle"`
	DisplayName string `json:"display_name,omitempty"`
}

// UpdateGroupRequest changes what's set; nil fields stay as they are.
type UpdateGroupRequest struct {
	DisplayName *string `json:"display_name,omitempty"`
	Description *string `json:"description,omitempty"`
	Visibility  *string `json:"visibility,omitempty"` // "public" or "private"
	// MaxQueuedPerRequester sets Group.MaxQueuedPerRequester; 0 removes the limit.
	MaxQueuedPerRequester *int `json:"max_queued_per_requester,omitempty"`
}

// GroupCard is a public group as Explore lists it.
type GroupCard struct {
	Handle        string    `json:"handle"`
	DisplayName   string    `json:"display_name,omitempty"`
	Description   string    `json:"description,omitempty"`
	Members       int       `json:"members"`
	Projects      int       `json:"projects"`
	OpenTasks     int       `json:"open_tasks"`
	Completed7d   int       `json:"completed_7d"`
	RunnersOnline int       `json:"runners_online"`
	Role          string    `json:"role,omitempty"` // the caller's role, if they're a member
	CreatedAt     time.Time `json:"created_at"`
	People        []Member  `json:"people"` // the first few members, owners first
}

// Member is someone in a group.
type Member struct {
	Handle      string    `json:"handle"`
	DisplayName string    `json:"display_name,omitempty"`
	AvatarURL   string    `json:"avatar_url,omitempty"`
	Role        string    `json:"role"`
	Completed   int       `json:"completed"` // tasks their runners finished for this group (full list only)
	JoinedAt    time.Time `json:"joined_at"`
}

// Invite is a link that lets people join a group with a role. The link is
// shown once, when the invite is made; the server keeps only a hash of it.
type Invite struct {
	ID        int64     `json:"id"`
	Group     string    `json:"group"`
	Role      string    `json:"role"` // what accepting makes you
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	MaxUses   int       `json:"max_uses,omitempty"` // 0 means no limit
	Uses      int       `json:"uses"`
	Code      string    `json:"code,omitempty"` // only when the invite is made
	URL       string    `json:"url,omitempty"`  // <public url>/invite/<code>, likewise
}

type CreateInviteRequest struct {
	Role      string `json:"role"`                 // maintainer, member, contributor or requester
	ExpiresIn int64  `json:"expires_in,omitempty"` // seconds; default 7 days, at most 30
	MaxUses   int    `json:"max_uses,omitempty"`   // 0 means no limit
}

// InvitePreview is what an invite link shows before it's accepted.
type InvitePreview struct {
	Group       string    `json:"group"`
	DisplayName string    `json:"display_name,omitempty"`
	Description string    `json:"description,omitempty"`
	Visibility  string    `json:"visibility"`
	Members     int       `json:"members"`
	People      []Member  `json:"people"` // the first few members, owners first
	Role        string    `json:"role"`   // what accepting makes you
	InvitedBy   Member    `json:"invited_by"`
	ExpiresAt   time.Time `json:"expires_at"`
	CurrentRole string    `json:"current_role,omitempty"` // the caller's role, if they're already a member
}

// SetRoleRequest changes a member's role.
type SetRoleRequest struct {
	Role string `json:"role"`
}

// TransferRequest hands a group's primary ownership to another owner.
type TransferRequest struct {
	Handle string `json:"handle"`
}

// Person is someone as Explore and their profile show them. Only people in
// at least one public group appear.
type Person struct {
	Handle      string    `json:"handle"`
	DisplayName string    `json:"display_name,omitempty"`
	AvatarURL   string    `json:"avatar_url,omitempty"`
	GitHubLogin string    `json:"github_login,omitempty"`
	Groups      []string  `json:"groups"`    // public groups they belong to
	Completed   int       `json:"completed"` // tasks their runners finished in public groups
	CreatedAt   time.Time `json:"created_at"`
	// Profile is set on someone's profile page: their work that the viewer
	// can see.
	Profile *Profile `json:"profile,omitempty"`
}

// Profile is someone's work as a viewer may see it: in public groups, in
// groups the viewer belongs to, and (on your own profile) your own projects.
type Profile struct {
	Completed int              `json:"completed"` // tasks their runners finished
	PRsMerged int              `json:"prs_merged"`
	Agents    []string         `json:"agents"` // the agents their runners used
	Groups    []ProfileGroup   `json:"groups"`
	Projects  []ProfileProject `json:"projects"` // most recently worked on first
	Recent    []ProfileWork    `json:"recent"`   // latest finished tasks first
}

// ProfileGroup is a group someone belongs to.
type ProfileGroup struct {
	Handle      string `json:"handle"`
	DisplayName string `json:"display_name,omitempty"`
	Visibility  string `json:"visibility"` // public or private
	Role        string `json:"role"`
}

// ProfileProject is a project someone's runners worked on.
type ProfileProject struct {
	Project    string    `json:"project"`    // owner/name
	Visibility string    `json:"visibility"` // public, private, or personal (a project under their own handle)
	Completed  int       `json:"completed"`
	LastAt     time.Time `json:"last_at"`
}

// ProfileWork is a task someone's runner finished.
type ProfileWork struct {
	Project    string       `json:"project"`
	Number     int64        `json:"number"`
	Title      string       `json:"title"`
	Visibility string       `json:"visibility"`
	At         time.Time    `json:"at"`
	PR         *PullRequest `json:"pr,omitempty"` // the pull request jove opened for it, if any
}

type CreateProjectRequest struct {
	Owner   string              `json:"owner"`
	Name    string              `json:"name"`
	RepoURL string              `json:"repo_url,omitempty"`
	Repo    *ProjectRepoRequest `json:"repo,omitempty"` // connect or create through the GitHub App
}

type CreateTaskRequest struct {
	Title    string   `json:"title"`
	Spec     string   `json:"spec,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Priority string   `json:"priority,omitempty"` // defaults to normal
}

type Health struct {
	Status  string `json:"status"`
	Version string `json:"version"`
	// Backups says whether the daily backups beside the server's database
	// are keeping up: BackupsOK, BackupsStale or BackupsMissing. Left out
	// when the server keeps none there (docs/operations.md).
	Backups string `json:"backups,omitempty"`
}

// What Health.Backups can say.
const (
	BackupsOK      = "ok"      // the newest backup is under a day and a bit old
	BackupsStale   = "stale"   // the newest backup is older than that
	BackupsMissing = "missing" // there are no finished backups
)

// ClientHeader must accompany state-changing requests made with a session
// cookie. Browsers can't add it to cross-site requests, so it stops CSRF.
const ClientHeader = "X-Jove-Client"

// ErrorResponse is the body of every non-2xx response.
type ErrorResponse struct {
	Error Error `json:"error"`
}

type Error struct {
	Code    string `json:"code"` // see the Code* constants
	Message string `json:"message"`
}

// Error codes.
const (
	CodeNotFound       = "not_found"
	CodeConflict       = "conflict"
	CodeInvalid        = "invalid"
	CodeForbidden      = "forbidden"
	CodeUnauthorized   = "unauthorized"          // bad runner token
	CodeSignInRequired = "signin_required"       // no session or CLI token
	CodePending        = "authorization_pending" // `jove login` not approved yet
	CodeBadRequest     = "bad_request"
	CodeInternal       = "internal"
	CodeLeaseLost      = "lease_lost" // the runner no longer holds the task
	CodeCanceled       = "canceled"   // the task was canceled while running
)
