package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/github"
	"jove.run/jove/internal/store"
)

var repoNameRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

// tokenCache keeps installation tokens for most of their hour.
type tokenCache struct {
	mu     sync.Mutex
	tokens map[int64]cachedToken
}

type cachedToken struct {
	token   string
	expires time.Time
	perms   map[string]string // what the installation lets the app do; nil if GitHub didn't say
}

// installationToken returns a token for acting on an installation's repos.
func (s *Server) installationToken(ctx context.Context, id int64) (string, error) {
	t, err := s.installationAccess(ctx, id)
	return t.token, err
}

// installationAccess returns a token for acting on an installation's repos,
// and the permissions it carries.
func (s *Server) installationAccess(ctx context.Context, id int64) (cachedToken, error) {
	s.ghTokens.mu.Lock()
	if t, ok := s.ghTokens.tokens[id]; ok && time.Until(t.expires) > 5*time.Minute {
		s.ghTokens.mu.Unlock()
		return t, nil
	}
	s.ghTokens.mu.Unlock()

	app := s.githubApp()
	if app == nil {
		return cachedToken{}, errors.New("GitHub isn't connected")
	}
	jwt, err := github.AppJWT(*app, time.Now())
	if err != nil {
		return cachedToken{}, err
	}
	tok, err := s.gh.InstallationToken(ctx, jwt, id)
	if err != nil {
		return cachedToken{}, err
	}
	t := cachedToken{tok.Token, tok.ExpiresAt, tok.Permissions}
	s.ghTokens.mu.Lock()
	if s.ghTokens.tokens == nil {
		s.ghTokens.tokens = map[int64]cachedToken{}
	}
	s.ghTokens.tokens[id] = t
	s.ghTokens.mu.Unlock()
	return t, nil
}

// forgetInstallationToken drops a cached token GitHub stopped accepting.
func (s *Server) forgetInstallationToken(id int64) {
	s.ghTokens.mu.Lock()
	delete(s.ghTokens.tokens, id)
	s.ghTokens.mu.Unlock()
}

// userGitHubToken returns the person's GitHub token, refreshing it first if
// it's about to expire. It also returns their GitHub login.
func (s *Server) userGitHubToken(ctx context.Context, u store.User) (string, string, error) {
	sealed, login, err := s.store.GitHubTokens(ctx, u.ID)
	if err != nil {
		return "", "", err
	}
	plain, err := s.cfg.Secrets.Open(sealed.Access)
	if err != nil {
		return "", "", err
	}
	if sealed.AccessExpiresAt.IsZero() || time.Until(sealed.AccessExpiresAt) > 5*time.Minute {
		return string(plain), login, nil
	}
	refresh, err := s.cfg.Secrets.Open(sealed.Refresh)
	if err != nil || len(refresh) == 0 || time.Now().After(sealed.RefreshExpiresAt) {
		return "", "", &userError{"your GitHub sign-in expired; sign out and in again"}
	}
	tok, err := s.gh.Refresh(ctx, *s.githubApp(), string(refresh))
	if err != nil {
		return "", "", fmt.Errorf("refreshing the GitHub token: %w", err)
	}
	resealed, err := s.sealTokens(tok)
	if err != nil {
		return "", "", err
	}
	if err := s.store.PutGitHubTokens(ctx, u.ID, resealed); err != nil {
		return "", "", err
	}
	return tok.AccessToken, login, nil
}

// userError is shown to the person as is.
type userError struct{ msg string }

func (e *userError) Error() string { return e.msg }

func toInstallation(in github.Installation) store.Installation {
	return store.Installation{
		ID: in.ID, Account: in.Account.Login, AccountID: in.Account.ID, AccountType: in.Account.Type,
		RepositorySelection: in.RepositorySelection, Suspended: in.SuspendedAt != nil,
	}
}

// myInstallations lists installations the person can manage, keeping the
// stored copies current.
func (s *Server) myInstallations(ctx context.Context, u store.User) ([]store.Installation, error) {
	token, _, err := s.userGitHubToken(ctx, u)
	if err != nil {
		return nil, err
	}
	list, err := s.gh.UserInstallations(ctx, token)
	if err != nil {
		return nil, err
	}
	out := make([]store.Installation, 0, len(list))
	for _, gi := range list {
		in := toInstallation(gi)
		if err := s.store.UpsertInstallation(ctx, in); err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, nil
}

// githubInstalled is where GitHub sends people after they install the App
// or change its repositories. The install link carries the page to return
// to in state.
func (s *Server) githubInstalled(w http.ResponseWriter, r *http.Request) {
	u := s.actor(r)
	if u.ID == 0 {
		http.Redirect(w, r, "/auth/github/login?return_to="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
		return
	}
	if _, err := s.myInstallations(r.Context(), u); err != nil {
		s.log.Warn("syncing GitHub installations", "user", u.Handle, "err", err)
	}
	back := safeReturn(r.URL.Query().Get("state"))
	if id, _ := strconv.ParseInt(r.URL.Query().Get("installation_id"), 10, 64); id != 0 {
		sep := "?"
		if strings.Contains(back, "?") {
			sep = "&"
		}
		back += sep + "installation_id=" + strconv.FormatInt(id, 10)
	}
	http.Redirect(w, r, back, http.StatusFound)
}

func (s *Server) listInstallations(w http.ResponseWriter, r *http.Request) {
	mine, err := s.myInstallations(r.Context(), s.actor(r))
	if err != nil {
		s.githubFail(w, r, err)
		return
	}
	out := make([]api.GitHubAccount, 0, len(mine))
	for _, in := range mine {
		out = append(out, in.API())
	}
	s.reply(w, http.StatusOK, out)
}

func (s *Server) linkGroupGitHub(w http.ResponseWriter, r *http.Request) {
	var req api.LinkGitHubRequest
	if !s.decode(w, r, &req) {
		return
	}
	mine, err := s.myInstallations(r.Context(), s.actor(r))
	if err != nil {
		s.githubFail(w, r, err)
		return
	}
	if !slices.ContainsFunc(mine, func(in store.Installation) bool { return in.ID == req.InstallationID }) {
		s.replyError(w, http.StatusForbidden, api.CodeForbidden, "you can't manage that GitHub installation")
		return
	}
	if err := s.store.LinkGroupGitHub(r.Context(), s.actor(r), r.PathValue("group"), req.InstallationID); err != nil {
		s.respond(w, r, 0, nil, err)
		return
	}
	g, err := s.store.GetGroup(r.Context(), s.actor(r), r.PathValue("group"))
	s.respond(w, r, http.StatusOK, g, err)
}

func (s *Server) unlinkGroupGitHub(w http.ResponseWriter, r *http.Request) {
	if err := s.store.UnlinkGroupGitHub(r.Context(), s.actor(r), r.PathValue("group")); err != nil {
		s.respond(w, r, 0, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// groupRepos lists the repositories the group's GitHub link can reach.
func (s *Server) groupRepos(w http.ResponseWriter, r *http.Request) {
	in, role, err := s.store.GroupGitHub(r.Context(), s.actor(r), r.PathValue("group"))
	if err != nil {
		s.respond(w, r, 0, nil, err)
		return
	}
	if role != api.RoleOwner && role != api.RoleMaintainer {
		s.replyError(w, http.StatusForbidden, api.CodeForbidden, "only owners and maintainers manage repositories")
		return
	}
	if in == nil {
		s.replyError(w, http.StatusConflict, api.CodeConflict, "connect this group to GitHub first")
		return
	}
	token, err := s.installationToken(r.Context(), in.ID)
	if err != nil {
		s.githubFail(w, r, err)
		return
	}
	repos, err := s.gh.InstallationRepos(r.Context(), token)
	if err != nil {
		s.githubFail(w, r, err)
		return
	}
	out := make([]api.Repo, 0, len(repos))
	for _, rp := range repos {
		out = append(out, apiRepo(rp))
	}
	slices.SortFunc(out, func(a, b api.Repo) int { return strings.Compare(strings.ToLower(a.FullName), strings.ToLower(b.FullName)) })
	s.reply(w, http.StatusOK, out)
}

func apiRepo(r github.Repo) api.Repo {
	return api.Repo{FullName: r.FullName, HTMLURL: r.HTMLURL, Private: r.Private, Description: r.Description, DefaultBranch: r.DefaultBranch}
}

// setProjectRepo connects an existing project to a repository, or creates one.
func (s *Server) setProjectRepo(w http.ResponseWriter, r *http.Request) {
	var req api.ProjectRepoRequest
	if !s.decode(w, r, &req) {
		return
	}
	owner, project := r.PathValue("owner"), r.PathValue("project")
	repo, warning, err := s.resolveRepo(r.Context(), s.actor(r), owner, req)
	if err != nil {
		s.githubFail(w, r, err)
		return
	}
	p, err := s.store.SetProjectRepo(r.Context(), s.actor(r), owner, project, repo)
	p.Warning = warning
	s.respond(w, r, http.StatusOK, p, err)
}

// resolveRepo finds (or creates) the repository a request names, in the
// group's linked GitHub account, and checks jove can reach it.
func (s *Server) resolveRepo(ctx context.Context, actor store.User, group string, req api.ProjectRepoRequest) (store.ProjectRepo, string, error) {
	in, role, err := s.store.GroupGitHub(ctx, actor, group)
	if err != nil {
		return store.ProjectRepo{}, "", err
	}
	if role != api.RoleOwner && role != api.RoleMaintainer {
		return store.ProjectRepo{}, "", &userError{"only owners and maintainers manage repositories"}
	}
	if in == nil {
		return store.ProjectRepo{}, "", &userError{"connect this group to GitHub first, in the group's settings"}
	}
	token, err := s.installationToken(ctx, in.ID)
	if err != nil {
		return store.ProjectRepo{}, "", err
	}
	manage := in.API().ManageURL

	switch {
	case req.Connect != "":
		rp, err := s.gh.GetRepo(ctx, token, req.Connect)
		if err != nil {
			return store.ProjectRepo{}, "", &userError{fmt.Sprintf("jove can't reach %s. Give the jove app access to it at %s", req.Connect, manage)}
		}
		return store.ProjectRepo{ID: rp.ID, FullName: rp.FullName, HTMLURL: rp.HTMLURL, InstallationID: in.ID}, "", nil

	case req.Create != nil:
		name := strings.TrimSpace(req.Create.Name)
		if !repoNameRE.MatchString(name) {
			return store.ProjectRepo{}, "", &userError{"repository names use letters, digits, '.', '_' and '-'"}
		}
		nr := github.NewRepo{Name: name, Description: req.Create.Description, Private: req.Create.Private, AutoInit: true}
		var rp github.Repo
		if in.AccountType == "Organization" {
			rp, err = s.gh.CreateOrgRepo(ctx, token, in.Account, nr)
		} else {
			userToken, login, terr := s.userGitHubToken(ctx, actor)
			if terr != nil {
				return store.ProjectRepo{}, "", terr
			}
			if !strings.EqualFold(login, in.Account) {
				return store.ProjectRepo{}, "", &userError{fmt.Sprintf("only %s can create repositories in their personal account", in.Account)}
			}
			rp, err = s.gh.CreateUserRepo(ctx, userToken, nr)
		}
		var ghErr *github.Error
		switch {
		case errors.As(err, &ghErr) && ghErr.Status == http.StatusUnprocessableEntity:
			return store.ProjectRepo{}, "", &userError{fmt.Sprintf("GitHub couldn't create %s/%s: %s", in.Account, name, ghErr.Message)}
		case errors.As(err, &ghErr) && (ghErr.Status == http.StatusForbidden || ghErr.Status == http.StatusNotFound):
			return store.ProjectRepo{}, "", &userError{fmt.Sprintf("GitHub didn't let jove create repositories in %s. Create %s on GitHub (https://github.com/new), then connect it here.", in.Account, name)}
		case err != nil:
			return store.ProjectRepo{}, "", err
		}
		out := store.ProjectRepo{ID: rp.ID, FullName: rp.FullName, HTMLURL: rp.HTMLURL, InstallationID: in.ID}
		// With "selected repositories", a new repo may not be in the installation yet.
		if _, err := s.gh.GetRepo(ctx, token, rp.FullName); err != nil {
			return out, fmt.Sprintf("Created %s, but the jove app can't reach it yet. Add it to the app's repositories at %s", rp.FullName, manage), nil
		}
		return out, "", nil
	}
	return store.ProjectRepo{}, "", &userError{"say which repository to connect or create"}
}

// githubFail reports a failed GitHub step without leaking internals.
func (s *Server) githubFail(w http.ResponseWriter, r *http.Request, err error) {
	var ue *userError
	switch {
	case errors.As(err, &ue):
		s.replyError(w, http.StatusBadRequest, api.CodeInvalid, ue.msg)
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrForbidden), errors.Is(err, store.ErrInvalid), errors.Is(err, store.ErrConflict):
		s.respond(w, r, 0, nil, err)
	default:
		s.log.Error("github call failed", "path", r.URL.Path, "err", err)
		s.replyError(w, http.StatusBadGateway, "github", "GitHub didn't answer as expected; try again in a moment")
	}
}

// handleWebhook keeps installations current from GitHub's events, and
// follows the pull requests jove opened.
func (s *Server) handleWebhook(ctx context.Context, event string, body []byte) {
	if event == "pull_request" {
		s.pullRequestEvent(ctx, body)
		return
	}
	var payload struct {
		Action       string              `json:"action"`
		Installation github.Installation `json:"installation"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Installation.ID == 0 {
		return
	}
	var err error
	switch {
	case event == "installation" && payload.Action == "deleted":
		err = s.store.DeleteInstallation(ctx, payload.Installation.ID)
	case event == "installation" || event == "installation_repositories":
		in := toInstallation(payload.Installation)
		in.Suspended = payload.Action == "suspend" || (in.Suspended && payload.Action != "unsuspend")
		err = s.store.UpsertInstallation(ctx, in)
	}
	if err != nil {
		s.log.Error("applying webhook", "event", event, "err", err)
	}
}

// pullRequestEvent moves a task along when its pull request is merged,
// closed without merging, or reopened. Pull requests are matched by
// repository and number, so ones jove didn't open are ignored.
func (s *Server) pullRequestEvent(ctx context.Context, body []byte) {
	var p struct {
		Action      string `json:"action"`
		PullRequest struct {
			Number int  `json:"number"`
			Merged bool `json:"merged"`
		} `json:"pull_request"`
		Repository struct {
			ID       int64  `json:"id"`
			FullName string `json:"full_name"`
		} `json:"repository"`
		Sender struct {
			ID int64 `json:"id"`
		} `json:"sender"`
	}
	if err := json.Unmarshal(body, &p); err != nil || p.Repository.ID == 0 || p.PullRequest.Number == 0 {
		return
	}
	var state string
	switch {
	case p.Action == "closed" && p.PullRequest.Merged:
		state = api.PRMerged
	case p.Action == "closed":
		state = api.PRClosed
	case p.Action == "reopened":
		state = api.PROpen
	default:
		return
	}
	ours, err := s.store.ApplyPRChange(ctx, store.PRChange{
		RepoID: p.Repository.ID, Number: p.PullRequest.Number, State: state, SenderGitHubID: p.Sender.ID,
	})
	switch {
	case err != nil:
		s.log.Error("applying a pull request webhook", "repo", p.Repository.FullName, "number", p.PullRequest.Number, "err", err)
	case ours:
		s.log.Info("pull request "+state, "repo", p.Repository.FullName, "number", p.PullRequest.Number)
	}
}
