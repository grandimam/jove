// Package server is the jove HTTP API: the local server the desktop app,
// the CLI and runners talk to on this machine.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/github"
	"jove.run/jove/internal/naming"
	"jove.run/jove/internal/secrets"
	"jove.run/jove/internal/store"
)

const maxBodyBytes = 1 << 20

// Config configures a Server. Zero durations and counts get defaults.
type Config struct {
	Store   *store.Store
	Version string
	Log     *slog.Logger

	// PublicURL is where this machine reaches the server, e.g.
	// http://localhost:7070. GitHub sends sign-ins back to it.
	PublicURL string
	// SetupCodeFile, if set, is where Init also writes the one-time setup
	// code, so the desktop app that started the server can fill it in. It's
	// removed once GitHub is connected.
	SetupCodeFile string
	// Secrets encrypts what's kept at rest. Without it, GitHub sign-in and
	// setup are off.
	Secrets *secrets.Box
	// GitHub is the client for github.com; tests point it at a fake.
	GitHub *github.Client

	// DevUser, if set, is who every request without credentials acts as:
	// local development without GitHub.
	DevUser store.User

	// Web serves the browser UI; nil serves none.
	Web http.Handler

	Lease       time.Duration // how long a claim lasts without a heartbeat (default 60s)
	MaxExpiries int           // lease expiries before a task fails (default 3)
	MaxWait     time.Duration // longest a runner's poll is held open (default 30s)
	PRPoll      time.Duration // how often to ask GitHub about open pull requests (default 60s)
}

type Server struct {
	cfg     Config
	store   *store.Store
	log     *slog.Logger
	gh      *github.Client
	handler http.Handler
	hub     hub

	appMu    sync.RWMutex
	app      *github.App // nil until GitHub is connected
	ghTokens tokenCache  // installation tokens

	setupMu       sync.Mutex
	setupSessions map[string]time.Time // setup cookie → expiry
	setupStates   map[string]time.Time // manifest state → expiry

	publishWake    chan struct{} // a completion left a pull request to open
	publishBackoff time.Duration // first wait between tries at opening one
	inline         inlineBudget  // what goes inline when building a commit; defaultInline

	stopOnce sync.Once
	stopping chan struct{} // closed by Stop; ends held polls
}

func New(cfg Config) *Server {
	if cfg.Lease <= 0 {
		cfg.Lease = 60 * time.Second
	}
	if cfg.MaxExpiries <= 0 {
		cfg.MaxExpiries = 3
	}
	if cfg.MaxWait <= 0 {
		cfg.MaxWait = 30 * time.Second
	}
	if cfg.PRPoll <= 0 {
		cfg.PRPoll = time.Minute
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.GitHub == nil {
		cfg.GitHub = github.New()
	}
	cfg.PublicURL = strings.TrimRight(cfg.PublicURL, "/")
	// Busy runners heartbeat every Lease/3; allow two missed beats.
	cfg.Store.SetOnlineWindow(max(2*cfg.Lease/3, 5*time.Second))
	s := &Server{
		cfg: cfg, store: cfg.Store, log: cfg.Log, gh: cfg.GitHub,
		setupSessions: map[string]time.Time{}, setupStates: map[string]time.Time{},
		publishWake: make(chan struct{}, 1), publishBackoff: 2 * time.Second, inline: defaultInline,
		stopping: make(chan struct{}),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.health)
	mux.HandleFunc("GET /v1/me", s.me)

	// Sign-in, setup and `jove login`.
	mux.HandleFunc("GET /v1/auth/status", s.authStatus)
	mux.HandleFunc("GET /auth/github/login", s.githubLogin)
	mux.HandleFunc("GET /auth/github/callback", s.githubCallback)
	mux.HandleFunc("POST /auth/logout", s.logout)
	mux.HandleFunc("POST /v1/setup/verify", s.setupVerify)
	mux.HandleFunc("POST /v1/setup/manifest", s.setupManifest)
	mux.HandleFunc("GET /setup/github/created", s.setupCreated)
	mux.HandleFunc("GET /github/installed", s.githubInstalled)
	mux.HandleFunc("GET /v1/github/installations", s.listInstallations)
	mux.HandleFunc("PUT /v1/groups/{group}/github", s.linkGroupGitHub)
	mux.HandleFunc("DELETE /v1/groups/{group}/github", s.unlinkGroupGitHub)
	mux.HandleFunc("GET /v1/groups/{group}/github/repos", s.groupRepos)
	mux.HandleFunc("PUT /v1/projects/{owner}/{project}/repo", s.setProjectRepo)
	mux.HandleFunc("POST /v1/auth/device", s.deviceStart)
	mux.HandleFunc("POST /v1/auth/device/token", s.deviceToken)
	mux.HandleFunc("GET /v1/auth/device/{code}", s.deviceInfo)
	mux.HandleFunc("POST /v1/auth/device/{code}/approve", s.deviceDecide(true))
	mux.HandleFunc("POST /v1/auth/device/{code}/deny", s.deviceDecide(false))
	mux.HandleFunc("DELETE /v1/auth/token", s.revokeToken)
	mux.HandleFunc("POST /v1/groups", s.createGroup)
	mux.HandleFunc("GET /v1/groups", s.listGroups)
	mux.HandleFunc("GET /v1/groups/{group}", s.getGroup)
	mux.HandleFunc("GET /v1/groups/{group}/members", func(w http.ResponseWriter, r *http.Request) {
		m, err := s.store.GroupMembers(r.Context(), s.actor(r), r.PathValue("group"))
		s.respond(w, r, http.StatusOK, m, err)
	})
	mux.HandleFunc("PATCH /v1/groups/{group}", s.updateGroup)
	mux.HandleFunc("POST /v1/groups/{group}/join", s.joinGroup)
	mux.HandleFunc("POST /v1/groups/{group}/leave", s.leaveGroup)
	s.memberRoutes(mux)
	mux.HandleFunc("GET /v1/explore/groups", s.exploreGroups)
	mux.HandleFunc("GET /v1/explore/people", s.explorePeople)
	mux.HandleFunc("GET /v1/people/{handle}", s.person)
	mux.HandleFunc("POST /v1/projects", s.createProject)
	mux.HandleFunc("GET /v1/projects", s.listProjects)
	mux.HandleFunc("POST /v1/projects/{owner}/{project}/tasks", s.createTask)
	mux.HandleFunc("GET /v1/projects/{owner}/{project}/tasks", s.listTasks)
	mux.HandleFunc("GET /v1/projects/{owner}/{project}/tasks/{number}", s.getTask)
	mux.HandleFunc("POST /v1/projects/{owner}/{project}/tasks/{number}/cancel", s.cancelTask)
	mux.HandleFunc("POST /v1/projects/{owner}/{project}/tasks/{number}/retry", s.retryTask)
	s.reviewRoutes(mux)
	mux.HandleFunc("GET /v1/projects/{owner}/{project}/runners", s.projectRunners)
	mux.HandleFunc("GET /v1/insights/{owner}", s.insights)
	mux.HandleFunc("GET /v1/insights/{owner}/{project}", s.insights)

	// Runners: registration and listing act as a person; the rest
	// authenticate with the runner's own token.
	mux.HandleFunc("POST /v1/runners", s.registerRunner)
	mux.HandleFunc("GET /v1/runners", s.listRunners)
	mux.HandleFunc("GET /v1/runner/next-task", s.asRunner(s.nextTask))
	mux.HandleFunc("POST /v1/runner/attempts/{id}/heartbeat", s.asRunner(s.heartbeat))
	mux.HandleFunc("POST /v1/runner/attempts/{id}/done", s.asRunner(s.done))
	mux.HandleFunc("POST /v1/runner/attempts/{id}/fail", s.asRunner(s.fail))
	mux.HandleFunc("POST /v1/runner/attempts/{id}/release", s.asRunner(s.release))

	// Everything else: unknown API paths get a JSON 404; other GETs go to
	// the web app.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		isRead := r.Method == http.MethodGet || r.Method == http.MethodHead
		if cfg.Web == nil || !isRead || strings.HasPrefix(r.URL.Path, "/v1/") {
			s.replyError(w, http.StatusNotFound, api.CodeNotFound, "no such endpoint: "+r.Method+" "+r.URL.Path)
			return
		}
		cfg.Web.ServeHTTP(w, r)
	})

	s.handler = s.logRequests(s.authenticate(mux))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

// Run does the server's background work until ctx is done: it expires the
// leases of runners that stopped heartbeating, and opens the pull requests
// completed tasks are waiting on (starting with any a restart interrupted).
// It returns once both have stopped.
func (s *Server) Run(ctx context.Context) {
	if err := s.store.ClearPolling(ctx); err != nil {
		s.log.Error("clearing stale polls", "err", err)
	}
	published := make(chan struct{})
	go func() {
		defer close(published)
		s.publishLoop(ctx)
	}()
	defer func() { <-published }()
	followed := make(chan struct{})
	go func() {
		defer close(followed)
		s.prLoop(ctx)
	}()
	defer func() { <-followed }()
	every := min(max(s.cfg.Lease/4, 50*time.Millisecond), 5*time.Second)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		n, err := s.store.ExpireLeases(ctx, s.cfg.MaxExpiries)
		if err != nil {
			if ctx.Err() == nil {
				s.log.Error("expiring leases", "err", err)
			}
			continue
		}
		if n > 0 {
			s.log.Info("requeued tasks whose runner stopped responding", "count", n)
			s.hub.notify()
		}
	}
}

// Stop ends every held poll so the HTTP server can shut down promptly.
// Pass it to http.Server.RegisterOnShutdown.
func (s *Server) Stop() { s.stopOnce.Do(func() { close(s.stopping) }) }

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	s.reply(w, http.StatusOK, api.Health{Status: "ok", Version: s.cfg.Version})
}

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request) {
	var req api.CreateGroupRequest
	if !s.decode(w, r, &req) {
		return
	}
	g, err := s.store.CreateGroup(r.Context(), s.actor(r), req)
	s.respond(w, r, http.StatusCreated, g, err)
}

func (s *Server) listGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := s.store.ListGroups(r.Context(), s.actor(r))
	s.respond(w, r, http.StatusOK, groups, err)
}

func (s *Server) getGroup(w http.ResponseWriter, r *http.Request) {
	g, err := s.store.GetGroup(r.Context(), s.actor(r), r.PathValue("group"))
	s.respond(w, r, http.StatusOK, g, err)
}

func (s *Server) updateGroup(w http.ResponseWriter, r *http.Request) {
	var req api.UpdateGroupRequest
	if !s.decode(w, r, &req) {
		return
	}
	g, err := s.store.UpdateGroup(r.Context(), s.actor(r), r.PathValue("group"), req)
	s.respond(w, r, http.StatusOK, g, err)
}

func (s *Server) joinGroup(w http.ResponseWriter, r *http.Request) {
	g, err := s.store.JoinGroup(r.Context(), s.actor(r), r.PathValue("group"))
	s.respond(w, r, http.StatusOK, g, err)
}

func (s *Server) leaveGroup(w http.ResponseWriter, r *http.Request) {
	if err := s.store.LeaveGroup(r.Context(), s.actor(r), r.PathValue("group")); err != nil {
		s.respond(w, r, 0, nil, err)
		return
	}
	s.hub.notify() // tasks their runners held are back in the queue
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) exploreGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := s.store.ExploreGroups(r.Context(), s.actor(r), r.URL.Query().Get("q"))
	s.respond(w, r, http.StatusOK, groups, err)
}

func (s *Server) explorePeople(w http.ResponseWriter, r *http.Request) {
	people, err := s.store.ExplorePeople(r.Context(), r.URL.Query().Get("q"))
	s.respond(w, r, http.StatusOK, people, err)
}

func (s *Server) person(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.Person(r.Context(), s.actor(r), r.PathValue("handle"))
	s.respond(w, r, http.StatusOK, p, err)
}

// createProject creates the project, then connects or creates its
// repository if asked. A failed repository step leaves the project in place
// and says why, so it can be connected later from Settings.
func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	var req api.CreateProjectRequest
	if !s.decode(w, r, &req) {
		return
	}
	p, err := s.store.CreateProject(r.Context(), s.actor(r), req)
	if err != nil || req.Repo == nil {
		s.respond(w, r, http.StatusCreated, p, err)
		return
	}
	repo, warning, err := s.resolveRepo(r.Context(), s.actor(r), req.Owner, *req.Repo)
	if err != nil {
		var ue *userError
		if errors.As(err, &ue) {
			p.Warning = "The project was created, but not its repository: " + ue.msg
		} else {
			s.log.Error("setting up the repository", "project", p.Ref(), "err", err)
			p.Warning = "The project was created, but GitHub didn't set up the repository. Connect it from the project's settings."
		}
		s.reply(w, http.StatusCreated, p)
		return
	}
	connected, err := s.store.SetProjectRepo(r.Context(), s.actor(r), req.Owner, req.Name, repo)
	connected.Warning = warning
	s.respond(w, r, http.StatusCreated, connected, err)
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := s.store.ListProjects(r.Context(), s.actor(r), r.URL.Query().Get("owner"))
	s.respond(w, r, http.StatusOK, projects, err)
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	var req api.CreateTaskRequest
	if !s.decode(w, r, &req) {
		return
	}
	t, err := s.store.CreateTask(r.Context(), s.actor(r), r.PathValue("owner"), r.PathValue("project"), req)
	if err == nil {
		s.hub.notify()
	}
	s.respond(w, r, http.StatusCreated, t, err)
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.store.ListTasks(r.Context(), s.actor(r), r.PathValue("owner"), r.PathValue("project"), r.URL.Query().Get("status"))
	s.respond(w, r, http.StatusOK, tasks, err)
}

func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	n, ok := s.taskNumber(w, r)
	if !ok {
		return
	}
	t, err := s.store.GetTask(r.Context(), s.actor(r), r.PathValue("owner"), r.PathValue("project"), n)
	s.respond(w, r, http.StatusOK, t, err)
}

func (s *Server) cancelTask(w http.ResponseWriter, r *http.Request) {
	n, ok := s.taskNumber(w, r)
	if !ok {
		return
	}
	t, err := s.store.CancelTask(r.Context(), s.actor(r), r.PathValue("owner"), r.PathValue("project"), n)
	s.respond(w, r, http.StatusOK, t, err)
}

func (s *Server) retryTask(w http.ResponseWriter, r *http.Request) {
	n, ok := s.taskNumber(w, r)
	if !ok {
		return
	}
	t, err := s.store.RetryTask(r.Context(), s.actor(r), r.PathValue("owner"), r.PathValue("project"), n)
	if err == nil {
		s.hub.notify()
	}
	s.respond(w, r, http.StatusOK, t, err)
}

func (s *Server) projectRunners(w http.ResponseWriter, r *http.Request) {
	runners, err := s.store.ProjectRunners(r.Context(), s.actor(r), r.PathValue("owner"), r.PathValue("project"))
	s.respond(w, r, http.StatusOK, runners, err)
}

// insights serves a group's (or one project's) stats. ?days= sets the range
// (default 30) and ?tz= the viewer's offset from UTC in minutes, so days
// line up with their calendar.
func (s *Server) insights(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	days, err := strconv.Atoi(q.Get("days"))
	if err != nil {
		days = 30
	}
	tz, _ := strconv.Atoi(q.Get("tz"))
	in, err := s.store.Insights(r.Context(), s.actor(r), r.PathValue("owner"), r.PathValue("project"), days, tz)
	s.respond(w, r, http.StatusOK, in, err)
}

func (s *Server) registerRunner(w http.ResponseWriter, r *http.Request) {
	var req api.RegisterRunnerRequest
	if !s.decode(w, r, &req) {
		return
	}
	runner, token, err := s.store.RegisterRunner(r.Context(), s.actor(r), req)
	if err == nil {
		s.hub.notify() // re-registering may have requeued the old process's task
	}
	s.respond(w, r, http.StatusCreated, api.RegisterRunnerResponse{Runner: runner, Token: token}, err)
}

func (s *Server) listRunners(w http.ResponseWriter, r *http.Request) {
	runners, err := s.store.ListRunners(r.Context(), s.actor(r))
	s.respond(w, r, http.StatusOK, runners, err)
}

// asRunner authenticates a runner by its bearer token.
func (s *Server) asRunner(h func(http.ResponseWriter, *http.Request, store.Runner)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		runner, err := s.store.RunnerByToken(r.Context(), token)
		if err != nil {
			s.respond(w, r, 0, nil, err)
			return
		}
		h(w, r, runner)
	}
}

// nextTask long-polls: it answers as soon as there's a task for this runner,
// or with 204 No Content once the wait runs out.
func (s *Server) nextTask(w http.ResponseWriter, r *http.Request, runner store.Runner) {
	wait, err := parseWait(r.URL.Query().Get("wait"), s.cfg.MaxWait)
	if err != nil {
		s.replyError(w, http.StatusBadRequest, api.CodeBadRequest, err.Error())
		return
	}
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	if err := s.store.RunnerPolling(r.Context(), runner, true); err != nil {
		s.respond(w, r, 0, nil, err)
		return
	}
	defer func() {
		// The request may already be canceled (the runner hung up).
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.store.RunnerPolling(ctx, runner, false); err != nil {
			s.log.Warn("recording end of poll", "err", err)
		}
	}()
	var capTimer *time.Timer
	defer func() {
		if capTimer != nil {
			capTimer.Stop()
		}
	}()
	for {
		changed := s.hub.wait()
		claim, ok, err := s.store.ClaimTask(r.Context(), runner, s.cfg.Lease)
		if err != nil {
			s.respond(w, r, 0, nil, err)
			return
		}
		if ok {
			if r.Context().Err() != nil {
				// The runner hung up while we claimed; don't strand the task.
				s.giveBack(runner, claim.AttemptID)
				return
			}
			if claim.Repo != nil {
				access, err := s.repoAccess(r.Context(), *claim.Repo)
				if err != nil {
					if s.claimFailed(runner, claim, err) {
						continue // that task failed; look for another
					}
					s.replyError(w, http.StatusServiceUnavailable, "github",
						"jove couldn't get access to "+claim.Repo.FullName+" from GitHub just now; try again shortly")
					return
				}
				claim.Claim.Repo = access
			}
			s.reply(w, http.StatusOK, claim.Claim)
			return
		}
		// A runner at a daily cap gets nothing until the cap lifts. Nothing
		// notifies the hub when that happens, so set an alarm for it.
		rest, err := s.store.RestingFor(r.Context(), runner)
		if err != nil {
			s.respond(w, r, 0, nil, err)
			return
		}
		var capLifts <-chan time.Time
		if rest > 0 {
			if capTimer != nil {
				capTimer.Stop()
			}
			capTimer = time.NewTimer(rest)
			capLifts = capTimer.C
		}
		select {
		case <-changed:
		case <-capLifts:
		case <-timeout.C:
			w.WriteHeader(http.StatusNoContent)
			return
		case <-s.stopping:
			w.WriteHeader(http.StatusNoContent)
			return
		case <-r.Context().Done():
			return
		}
	}
}

func (s *Server) giveBack(runner store.Runner, attemptID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := s.store.ReleaseAttempt(ctx, runner, attemptID, api.ReleaseRequest{Reason: "runner disconnected"}); err != nil {
		s.log.Warn("releasing claim after disconnect", "err", err)
		return
	}
	s.hub.notify()
}

func parseWait(v string, limit time.Duration) (time.Duration, error) {
	if v == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		secs, err2 := strconv.Atoi(v)
		if err2 != nil {
			return 0, errors.New(`wait should be a duration like "30s"`)
		}
		d = time.Duration(secs) * time.Second
	}
	return min(max(d, 0), limit), nil
}

func (s *Server) heartbeat(w http.ResponseWriter, r *http.Request, runner store.Runner) {
	id, ok := s.attemptID(w, r)
	if !ok {
		return
	}
	lease, err := s.store.Heartbeat(r.Context(), runner, id, s.cfg.Lease)
	s.respond(w, r, http.StatusOK, lease, err)
}

func (s *Server) done(w http.ResponseWriter, r *http.Request, runner store.Runner) {
	id, ok := s.attemptID(w, r)
	var req api.CompleteRequest
	// Changes carry whole files, so completions may be far larger than
	// anything else.
	if !ok || !s.decodeUpTo(w, r, &req, api.MaxCompleteBytes) {
		return
	}
	t, err := s.store.CompleteAttempt(r.Context(), runner, id, req)
	if err == nil && t.PR != nil && t.PR.State == api.PROpening {
		s.wakePublisher()
	}
	s.respond(w, r, http.StatusOK, t, err)
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, runner store.Runner) {
	id, ok := s.attemptID(w, r)
	var req api.FailRequest
	if !ok || !s.decode(w, r, &req) {
		return
	}
	t, err := s.store.FailAttempt(r.Context(), runner, id, req)
	s.respond(w, r, http.StatusOK, t, err)
}

func (s *Server) release(w http.ResponseWriter, r *http.Request, runner store.Runner) {
	id, ok := s.attemptID(w, r)
	var req api.ReleaseRequest
	if !ok || !s.decode(w, r, &req) {
		return
	}
	t, err := s.store.ReleaseAttempt(r.Context(), runner, id, req)
	if err == nil {
		s.hub.notify()
	}
	s.respond(w, r, http.StatusOK, t, err)
}

func (s *Server) attemptID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.replyError(w, http.StatusNotFound, api.CodeNotFound, "no such attempt")
		return 0, false
	}
	return id, true
}

func (s *Server) taskNumber(w http.ResponseWriter, r *http.Request) (int64, bool) {
	n, err := naming.ParseTaskNumber(r.PathValue("number"))
	if err != nil {
		s.replyError(w, http.StatusNotFound, api.CodeNotFound, err.Error())
		return 0, false
	}
	return n, true
}

func (s *Server) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	return s.decodeUpTo(w, r, v, maxBodyBytes)
}

// decodeUpTo reads a JSON body of at most limit bytes into v.
func (s *Server) decodeUpTo(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			s.replyError(w, http.StatusRequestEntityTooLarge, api.CodeInvalid,
				fmt.Sprintf("the request is larger than the %d MB jove accepts here", limit>>20))
			return false
		}
		s.replyError(w, http.StatusBadRequest, api.CodeBadRequest, "request body must be valid JSON: "+err.Error())
		return false
	}
	return true
}

func (s *Server) respond(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	if err == nil {
		s.reply(w, status, v)
		return
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.replyError(w, http.StatusNotFound, api.CodeNotFound, err.Error())
	case errors.Is(err, store.ErrConflict):
		s.replyError(w, http.StatusConflict, api.CodeConflict, err.Error())
	case errors.Is(err, store.ErrLeaseLost):
		s.replyError(w, http.StatusConflict, api.CodeLeaseLost, err.Error())
	case errors.Is(err, store.ErrTaskCanceled):
		s.replyError(w, http.StatusConflict, api.CodeCanceled, err.Error())
	case errors.Is(err, store.ErrInvalid):
		s.replyError(w, http.StatusBadRequest, api.CodeInvalid, err.Error())
	case errors.Is(err, store.ErrForbidden):
		s.replyError(w, http.StatusForbidden, api.CodeForbidden, err.Error())
	case errors.Is(err, store.ErrUnauthorized):
		s.replyError(w, http.StatusUnauthorized, api.CodeUnauthorized, err.Error())
	case errors.Is(err, store.ErrPending):
		s.replyError(w, http.StatusBadRequest, api.CodePending, err.Error())
	case r.Context().Err() != nil:
		// The client went away mid-request; nothing to tell it.
	default:
		s.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		s.replyError(w, http.StatusInternalServerError, api.CodeInternal, "internal error")
	}
}

func (s *Server) reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		s.log.Warn("writing response", "err", err)
	}
}

func (s *Server) replyError(w http.ResponseWriter, status int, code, msg string) {
	s.reply(w, status, api.ErrorResponse{Error: api.Error{Code: code, Message: msg}})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		level := slog.LevelInfo
		if strings.HasPrefix(r.URL.Path, "/v1/runner/") && rec.status < 400 {
			level = slog.LevelDebug // polls and heartbeats would drown everything else
		}
		s.log.Log(r.Context(), level, "request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "duration", time.Since(start).Round(time.Microsecond))
	})
}
