// Package github is the small slice of GitHub's API jove uses: the App
// manifest flow, user sign-in (OAuth for GitHub Apps), webhooks,
// installation tokens, and building commits and pull requests.
package github

import (
	"bytes"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Client talks to github.com. The base URLs are fields so tests can point
// them at a fake.
type Client struct {
	WebBase string // https://github.com
	APIBase string // https://api.github.com
	HTTP    *http.Client

	sleep func(context.Context, time.Duration) error // waits out rate limits; tests replace it
}

func New() *Client {
	return &Client{
		WebBase: "https://github.com",
		APIBase: "https://api.github.com",
		HTTP:    &http.Client{Timeout: 20 * time.Second},
	}
}

// App is a registered GitHub App's identity and credentials.
type App struct {
	ID            int64  `json:"id"`
	Slug          string `json:"slug"`
	HTMLURL       string `json:"html_url"`
	ClientID      string `json:"client_id"`
	ClientSecret  string `json:"client_secret"`
	WebhookSecret string `json:"webhook_secret"`
	PEM           string `json:"pem"`
	Owner         string `json:"owner"` // login of the account that owns it
}

// Manifest describes the App jove asks GitHub to create.
type Manifest struct {
	Name               string            `json:"name"`
	URL                string            `json:"url"`
	Description        string            `json:"description"`
	HookAttributes     map[string]any    `json:"hook_attributes"`
	RedirectURL        string            `json:"redirect_url"`
	CallbackURLs       []string          `json:"callback_urls"`
	SetupURL           string            `json:"setup_url"`
	SetupOnUpdate      bool              `json:"setup_on_update"`
	Public             bool              `json:"public"`
	DefaultPermissions map[string]string `json:"default_permissions"`
	DefaultEvents      []string          `json:"default_events"`
}

// JoveManifest is the App jove needs, served from publicURL. Sign-in itself
// needs no permissions (GET /user works with none). The rest is the least
// that covers working on repositories: creating repos (administration), code
// and branches (contents), and pull requests. GitHub rejects account-level
// permissions such as email_addresses in a manifest, so there are none.
func JoveManifest(name, publicURL string) Manifest {
	return Manifest{
		Name:           name,
		URL:            publicURL,
		Description:    "Pool your group's coding agents. Everyone brings their own; jove hands out the work.",
		HookAttributes: map[string]any{"url": publicURL + "/webhooks/github", "active": true},
		RedirectURL:    publicURL + "/setup/github/created",
		CallbackURLs:   []string{publicURL + "/auth/github/callback"},
		SetupURL:       publicURL + "/github/installed",
		SetupOnUpdate:  true,
		Public:         true,
		DefaultPermissions: map[string]string{
			"administration": "write",
			"contents":       "write",
			"pull_requests":  "write",
			"metadata":       "read",
		},
		DefaultEvents: []string{"pull_request", "repository"},
	}
}

// ManifestFormURL is where the manifest form is posted, for a personal
// account (org == "") or an organization.
func (c *Client) ManifestFormURL(org, state string) string {
	path := "/settings/apps/new"
	if org != "" {
		path = "/organizations/" + url.PathEscape(org) + "/settings/apps/new"
	}
	return c.WebBase + path + "?state=" + url.QueryEscape(state)
}

// ConvertManifest exchanges the code GitHub returns after the App is
// created for the App's credentials. The code is good for an hour.
func (c *Client) ConvertManifest(ctx context.Context, code string) (App, error) {
	var resp struct {
		App
		Owner struct {
			Login string `json:"login"`
		} `json:"owner"`
	}
	err := c.api(ctx, http.MethodPost, "/app-manifests/"+url.PathEscape(code)+"/conversions", "", nil, &resp)
	if err != nil {
		return App{}, err
	}
	app := resp.App
	app.Owner = resp.Owner.Login
	return app, nil
}

// AuthorizeURL starts sign-in: GitHub asks the person to authorize the App.
func (c *Client) AuthorizeURL(app App, redirectURI, state string) string {
	q := url.Values{"client_id": {app.ClientID}, "redirect_uri": {redirectURI}, "state": {state}}
	return c.WebBase + "/login/oauth/authorize?" + q.Encode()
}

// Token is a user access token. GitHub App user tokens last 8 hours and
// come with a refresh token that lasts 6 months.
type Token struct {
	AccessToken      string
	ExpiresAt        time.Time
	RefreshToken     string
	RefreshExpiresAt time.Time
}

// ExchangeCode turns the code from the sign-in callback into a user token.
func (c *Client) ExchangeCode(ctx context.Context, app App, code, redirectURI string) (Token, error) {
	return c.token(ctx, url.Values{
		"client_id": {app.ClientID}, "client_secret": {app.ClientSecret},
		"code": {code}, "redirect_uri": {redirectURI},
	})
}

// Refresh trades a refresh token for a new user token. The old pair stops
// working.
func (c *Client) Refresh(ctx context.Context, app App, refreshToken string) (Token, error) {
	return c.token(ctx, url.Values{
		"client_id": {app.ClientID}, "client_secret": {app.ClientSecret},
		"grant_type": {"refresh_token"}, "refresh_token": {refreshToken},
	})
}

func (c *Client) token(ctx context.Context, form url.Values) (Token, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.WebBase+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Token{}, err
	}
	defer resp.Body.Close()
	var body struct {
		AccessToken           string `json:"access_token"`
		ExpiresIn             int64  `json:"expires_in"`
		RefreshToken          string `json:"refresh_token"`
		RefreshTokenExpiresIn int64  `json:"refresh_token_expires_in"`
		Error                 string `json:"error"`
		ErrorDescription      string `json:"error_description"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return Token{}, fmt.Errorf("github token response: %w", err)
	}
	if body.Error != "" || body.AccessToken == "" {
		return Token{}, fmt.Errorf("github: %s %s", body.Error, body.ErrorDescription)
	}
	now := time.Now()
	t := Token{AccessToken: body.AccessToken, RefreshToken: body.RefreshToken}
	if body.ExpiresIn > 0 {
		t.ExpiresAt = now.Add(time.Duration(body.ExpiresIn) * time.Second)
	}
	if body.RefreshTokenExpiresIn > 0 {
		t.RefreshExpiresAt = now.Add(time.Duration(body.RefreshTokenExpiresIn) * time.Second)
	}
	return t, nil
}

// User is the signed-in person's GitHub profile.
type User struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
	Email     string `json:"email"`
}

func (c *Client) User(ctx context.Context, accessToken string) (User, error) {
	var u User
	return u, c.api(ctx, http.MethodGet, "/user", accessToken, nil, &u)
}

// VerifyWebhook checks a delivery's X-Hub-Signature-256 against the App's
// webhook secret.
func VerifyWebhook(secret string, body []byte, signature string) bool {
	sig, ok := strings.CutPrefix(signature, "sha256=")
	if !ok || secret == "" {
		return false
	}
	want, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), want)
}

// Error is a non-2xx response from the GitHub API.
type Error struct {
	Status  int
	Message string
	// Details are the messages GitHub lists under "errors", which often say
	// more than Message (a 422's Message is usually just "Validation Failed").
	Details []string
	// RateLimited means GitHub turned the request away for going over one of
	// its rate limits, primary or secondary, rather than for what it asked.
	RateLimited bool
	// RetryAfter is how long GitHub said to wait before trying again: its
	// retry-after header, or the time until x-ratelimit-reset once
	// x-ratelimit-remaining is 0. It's 0 if GitHub didn't say.
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	if len(e.Details) == 0 {
		return fmt.Sprintf("github: %d %s", e.Status, e.Message)
	}
	return fmt.Sprintf("github: %d %s (%s)", e.Status, e.Message, strings.Join(e.Details, "; "))
}

// Explain is the most useful thing GitHub said: the details if there are
// any, otherwise the message.
func (e *Error) Explain() string {
	if len(e.Details) > 0 {
		return strings.Join(e.Details, "; ")
	}
	return e.Message
}

// HasStatus reports whether err is a GitHub API error with one of statuses.
func HasStatus(err error, statuses ...int) bool {
	var e *Error
	if !errors.As(err, &e) {
		return false
	}
	for _, s := range statuses {
		if e.Status == s {
			return true
		}
	}
	return false
}

// RateLimitWaits says how long calls may wait out GitHub's rate limits; see
// WaitOutRateLimits.
type RateLimitWaits struct {
	Max    time.Duration                        // the longest single wait; if GitHub asks for longer, the call fails
	Total  time.Duration                        // every wait together, across all the calls under the context
	OnWait func(wait time.Duration, err *Error) // called before each wait, if set
}

type rateLimitKey struct{}

type rateLimitBudget struct {
	RateLimitWaits
	mu   sync.Mutex
	left time.Duration
}

// WaitOutRateLimits returns a context under which a call that GitHub turns
// away for going over a rate limit waits as long as GitHub says, then tries
// again, rather than failing, within w's limits. GitHub's docs say to wait
// for its retry-after header, or until x-ratelimit-reset once
// x-ratelimit-remaining is 0, or otherwise for at least a minute, backing
// off further if it keeps happening; and that an integration that keeps
// sending requests while it's limited may be banned. Calls without it fail
// at once with the rate limit error, which suits anything a person is
// waiting on.
func WaitOutRateLimits(ctx context.Context, w RateLimitWaits) context.Context {
	return context.WithValue(ctx, rateLimitKey{}, &rateLimitBudget{RateLimitWaits: w, left: w.Total})
}

// take reserves a wait of d, reporting false if it's longer than allowed.
func (b *rateLimitBudget) take(d time.Duration) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if d > b.Max || d > b.left {
		return false
	}
	b.left -= d
	return true
}

// api sends a request, waiting out rate limits if ctx allows it (see
// WaitOutRateLimits).
func (c *Client) api(ctx context.Context, method, path, token string, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	budget, _ := ctx.Value(rateLimitKey{}).(*rateLimitBudget)
	for limited := 0; ; limited++ {
		err := c.do(ctx, method, path, token, body, out)
		var e *Error
		if budget == nil || !errors.As(err, &e) || !e.RateLimited {
			return err
		}
		wait := e.RetryAfter
		if wait <= 0 {
			wait = time.Minute << min(limited, 10) // a minute, then doubling
		}
		if !budget.take(wait) {
			return err
		}
		if budget.OnWait != nil {
			budget.OnWait(wait, e)
		}
		if c.wait(ctx, wait) != nil {
			return err
		}
	}
}

func (c *Client) wait(ctx context.Context, d time.Duration) error {
	if c.sleep != nil {
		return c.sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Client) do(ctx context.Context, method, path, token string, body []byte, out any) error {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.APIBase+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e struct {
			Message string            `json:"message"`
			Errors  []json.RawMessage `json:"errors"`
		}
		json.NewDecoder(resp.Body).Decode(&e)
		out := &Error{Status: resp.StatusCode, Message: e.Message, RetryAfter: retryAfter(resp.Header, time.Now())}
		// Primary and secondary limits both answer 403 or 429; a 403 is a
		// limit only if GitHub says so, since it also means "not allowed".
		out.RateLimited = resp.StatusCode == http.StatusTooManyRequests ||
			resp.StatusCode == http.StatusForbidden && (resp.Header.Get("Retry-After") != "" ||
				resp.Header.Get("X-RateLimit-Remaining") == "0" ||
				strings.Contains(strings.ToLower(e.Message), "rate limit"))
		for _, raw := range e.Errors {
			// Each entry is an object with a message, or sometimes a bare string.
			var d struct {
				Message string `json:"message"`
			}
			var s string
			switch {
			case json.Unmarshal(raw, &d) == nil && d.Message != "":
				out.Details = append(out.Details, d.Message)
			case json.Unmarshal(raw, &s) == nil && s != "":
				out.Details = append(out.Details, s)
			}
		}
		return out
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// retryAfter reads how long GitHub said to wait from a response's headers,
// in the order GitHub's docs give: retry-after (in seconds), then, if
// x-ratelimit-remaining is 0, x-ratelimit-reset (in UTC epoch seconds).
func retryAfter(h http.Header, now time.Time) time.Duration {
	if s := strings.TrimSpace(h.Get("Retry-After")); s != "" {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil && n >= 0 {
			return time.Duration(n) * time.Second
		}
		if t, err := http.ParseTime(s); err == nil {
			return max(t.Sub(now), 0)
		}
	}
	if h.Get("X-RateLimit-Remaining") == "0" {
		if n, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			// The reset is in whole seconds; one more makes sure it's passed.
			return max(time.Unix(n, 0).Sub(now), 0) + time.Second
		}
	}
	return 0
}

// AppJWT is the App's own credential: a short-lived JWT signed with its
// private key, used to ask for installation tokens.
func AppJWT(app App, now time.Time) (string, error) {
	block, _ := pem.Decode([]byte(app.PEM))
	if block == nil {
		return "", errors.New("github: the App's private key isn't PEM")
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		k8, err8 := x509.ParsePKCS8PrivateKey(block.Bytes)
		rsaKey, ok := k8.(*rsa.PrivateKey)
		if err8 != nil || !ok {
			return "", fmt.Errorf("github: reading the App's private key: %w", err)
		}
		key = rsaKey
	}
	issuer := any(app.ID)
	if app.ClientID != "" {
		issuer = app.ClientID // GitHub's recommended issuer
	}
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, err := json.Marshal(map[string]any{
		"iat": now.Add(-time.Minute).Unix(), // allow for clock drift
		"exp": now.Add(9 * time.Minute).Unix(),
		"iss": issuer,
	})
	if err != nil {
		return "", err
	}
	signing := header + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + enc.EncodeToString(sig), nil
}

// Installation is where the App is installed: a user or an organization.
type Installation struct {
	ID      int64 `json:"id"`
	Account struct {
		Login string `json:"login"`
		ID    int64  `json:"id"`
		Type  string `json:"type"` // "User" or "Organization"
	} `json:"account"`
	RepositorySelection string     `json:"repository_selection"` // "all" or "selected"
	SuspendedAt         *time.Time `json:"suspended_at"`
}

// Installation fetches one installation, as the App.
func (c *Client) Installation(ctx context.Context, appJWT string, id int64) (Installation, error) {
	var in Installation
	return in, c.api(ctx, http.MethodGet, fmt.Sprintf("/app/installations/%d", id), appJWT, nil, &in)
}

// InstallationToken mints a one-hour token for an installation, as the App.
// It can do everything the App may do on every repository the installation
// reaches; its Permissions say what that is.
func (c *Client) InstallationToken(ctx context.Context, appJWT string, id int64) (AccessToken, error) {
	var resp AccessToken
	err := c.api(ctx, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", id), appJWT, nil, &resp)
	return resp, err
}

// TokenScope narrows an installation token to some repositories and
// permissions.
type TokenScope struct {
	RepositoryIDs []int64           `json:"repository_ids,omitempty"`
	Permissions   map[string]string `json:"permissions,omitempty"`
}

// AccessToken is an installation token and what it can reach.
type AccessToken struct {
	Token        string            `json:"token"`
	ExpiresAt    time.Time         `json:"expires_at"`
	Permissions  map[string]string `json:"permissions"`
	Repositories []Repo            `json:"repositories"` // only listed for a scoped token
}

// ScopedToken mints a one-hour installation token, as the App, that can do
// only what scope allows. GitHub refuses (422) repositories the
// installation can't reach.
func (c *Client) ScopedToken(ctx context.Context, appJWT string, installationID int64, scope TokenScope) (AccessToken, error) {
	var resp AccessToken
	err := c.api(ctx, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", installationID), appJWT, scope, &resp)
	return resp, err
}

// UserInstallations lists the App's installations the person can manage,
// using their own user token.
func (c *Client) UserInstallations(ctx context.Context, userToken string) ([]Installation, error) {
	var resp struct {
		Installations []Installation `json:"installations"`
	}
	return resp.Installations, c.api(ctx, http.MethodGet, "/user/installations?per_page=100", userToken, nil, &resp)
}

// Repo is a repository as jove uses it.
type Repo struct {
	ID            int64  `json:"id"`
	FullName      string `json:"full_name"`
	Private       bool   `json:"private"`
	HTMLURL       string `json:"html_url"`
	DefaultBranch string `json:"default_branch"`
	Description   string `json:"description"`
}

// InstallationRepos lists what an installation can reach, with its token.
func (c *Client) InstallationRepos(ctx context.Context, installationToken string) ([]Repo, error) {
	var all []Repo
	for page := 1; page <= 10; page++ {
		var resp struct {
			Total        int    `json:"total_count"`
			Repositories []Repo `json:"repositories"`
		}
		if err := c.api(ctx, http.MethodGet, fmt.Sprintf("/installation/repositories?per_page=100&page=%d", page), installationToken, nil, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Repositories...)
		if len(all) >= resp.Total || len(resp.Repositories) == 0 {
			break
		}
	}
	return all, nil
}

// GetRepo fetches a repository by owner/name with the given token.
func (c *Client) GetRepo(ctx context.Context, token, fullName string) (Repo, error) {
	var r Repo
	return r, c.api(ctx, http.MethodGet, "/repos/"+fullName, token, nil, &r)
}

// GetRepoByID fetches a repository by GitHub's id for it, which stays the
// same when the repository is renamed or transferred.
func (c *Client) GetRepoByID(ctx context.Context, token string, id int64) (Repo, error) {
	var r Repo
	return r, c.api(ctx, http.MethodGet, repoPath(id), token, nil, &r)
}

// repoPath is the API path of a repository by its id. GitHub answers
// /repositories/{id}/... just as it does /repos/{owner}/{name}/..., and the
// id survives renames: a write to the old name gets a redirect, which HTTP
// clients follow as a GET, or a 404 once someone reuses the name.
func repoPath(id int64) string { return "/repositories/" + strconv.FormatInt(id, 10) }

// NewRepo is a repository to create.
type NewRepo struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Private     bool   `json:"private"`
	AutoInit    bool   `json:"auto_init"` // start with a README so there's a default branch
}

// CreateOrgRepo creates a repository in an organization (installation token
// with administration: write).
func (c *Client) CreateOrgRepo(ctx context.Context, token, org string, r NewRepo) (Repo, error) {
	var out Repo
	return out, c.api(ctx, http.MethodPost, "/orgs/"+url.PathEscape(org)+"/repos", token, r, &out)
}

// CreateUserRepo creates a repository under the signed-in person's own
// account (their user token).
func (c *Client) CreateUserRepo(ctx context.Context, userToken string, r NewRepo) (Repo, error) {
	var out Repo
	return out, c.api(ctx, http.MethodPost, "/user/repos", userToken, r, &out)
}

// The calls below build a commit without a clone, through GitHub's git data
// API, and open a pull request with it. They take an installation token with
// contents: write (and pull_requests: write for pulls), and the repository's
// id (see repoPath).

// CreateBlob stores a file's content in the repository and returns its SHA.
func (c *Client) CreateBlob(ctx context.Context, token string, repoID int64, content []byte) (string, error) {
	var resp struct {
		SHA string `json:"sha"`
	}
	in := map[string]string{"content": base64.StdEncoding.EncodeToString(content), "encoding": "base64"}
	return resp.SHA, c.api(ctx, http.MethodPost, repoPath(repoID)+"/git/blobs", token, in, &resp)
}

// Commit is a git commit object.
type Commit struct {
	SHA  string `json:"sha"`
	Tree struct {
		SHA string `json:"sha"`
	} `json:"tree"`
	Message string `json:"message"`
}

// GetCommit fetches a commit object by its full SHA.
func (c *Client) GetCommit(ctx context.Context, token string, repoID int64, sha string) (Commit, error) {
	var out Commit
	return out, c.api(ctx, http.MethodGet, repoPath(repoID)+"/git/commits/"+url.PathEscape(sha), token, nil, &out)
}

// TreeEntry is one file in a new tree: a blob GitHub already has (SHA), or
// a text file's content for GitHub to store as a blob itself (Content), or,
// with neither, the path deleted from the base tree.
type TreeEntry struct {
	Path    string
	Mode    string  // 100644, 100755, or 120000 for a symbolic link (its content is the target)
	SHA     string  // a blob from CreateBlob
	Content *string // or the file itself, UTF-8; it may be empty
}

// MarshalJSON writes the entry as GitHub wants it: "sha" or "content", never
// both; and for a deletion, "sha" present and null.
func (e TreeEntry) MarshalJSON() ([]byte, error) {
	type entry struct {
		Path    string  `json:"path"`
		Mode    string  `json:"mode"`
		Type    string  `json:"type"`
		SHA     *string `json:"sha,omitempty"`
		Content *string `json:"content,omitempty"`
	}
	type deletion struct {
		Path string  `json:"path"`
		Mode string  `json:"mode"`
		Type string  `json:"type"`
		SHA  *string `json:"sha"`
	}
	switch {
	case e.Content != nil:
		return json.Marshal(entry{Path: e.Path, Mode: e.Mode, Type: "blob", Content: e.Content})
	case e.SHA != "":
		return json.Marshal(entry{Path: e.Path, Mode: e.Mode, Type: "blob", SHA: &e.SHA})
	}
	return json.Marshal(deletion{Path: e.Path, Mode: e.Mode, Type: "blob"})
}

// CreateTree makes a tree from baseTree with entries applied, and returns
// its SHA. GitHub stores the blob for each entry given as Content.
func (c *Client) CreateTree(ctx context.Context, token string, repoID int64, baseTree string, entries []TreeEntry) (string, error) {
	var resp struct {
		SHA string `json:"sha"`
	}
	in := struct {
		BaseTree string      `json:"base_tree"`
		Tree     []TreeEntry `json:"tree"`
	}{baseTree, entries}
	return resp.SHA, c.api(ctx, http.MethodPost, repoPath(repoID)+"/git/trees", token, in, &resp)
}

// CreateCommit makes a commit of tree on top of parents and returns its SHA.
// GitHub records the App as its author.
func (c *Client) CreateCommit(ctx context.Context, token string, repoID int64, message, tree string, parents []string) (string, error) {
	var resp struct {
		SHA string `json:"sha"`
	}
	in := struct {
		Message string   `json:"message"`
		Tree    string   `json:"tree"`
		Parents []string `json:"parents"`
	}{message, tree, parents}
	return resp.SHA, c.api(ctx, http.MethodPost, repoPath(repoID)+"/git/commits", token, in, &resp)
}

// GetBranch returns the SHA a branch points at.
func (c *Client) GetBranch(ctx context.Context, token string, repoID int64, branch string) (string, error) {
	var resp struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	return resp.Object.SHA, c.api(ctx, http.MethodGet, repoPath(repoID)+"/git/ref/heads/"+branch, token, nil, &resp)
}

// CreateBranch points a new branch at sha. GitHub refuses (422) if the
// branch exists.
func (c *Client) CreateBranch(ctx context.Context, token string, repoID int64, branch, sha string) error {
	in := map[string]string{"ref": "refs/heads/" + branch, "sha": sha}
	return c.api(ctx, http.MethodPost, repoPath(repoID)+"/git/refs", token, in, nil)
}

// MoveBranch points an existing branch at sha, even if that isn't a
// fast-forward.
func (c *Client) MoveBranch(ctx context.Context, token string, repoID int64, branch, sha string) error {
	in := map[string]any{"sha": sha, "force": true}
	return c.api(ctx, http.MethodPatch, repoPath(repoID)+"/git/refs/heads/"+branch, token, in, nil)
}

// PullRequest is a pull request as jove uses it.
type PullRequest struct {
	Number  int    `json:"number"`
	HTMLURL string `json:"html_url"`
	State   string `json:"state"` // open or closed
}

// NewPullRequest is a pull request to open.
type NewPullRequest struct {
	Title string `json:"title"`
	Head  string `json:"head"` // a branch in the same repository
	Base  string `json:"base"`
	Body  string `json:"body"`
}

// CreatePull opens a pull request. GitHub refuses (422) if one is already
// open from the same branch.
func (c *Client) CreatePull(ctx context.Context, token string, repoID int64, pr NewPullRequest) (PullRequest, error) {
	var out PullRequest
	return out, c.api(ctx, http.MethodPost, repoPath(repoID)+"/pulls", token, pr, &out)
}

// ClosePull closes a pull request without merging it. GitHub refuses (422)
// to close one that's already merged.
func (c *Client) ClosePull(ctx context.Context, token string, repoID int64, number int) error {
	in := map[string]string{"state": "closed"}
	return c.api(ctx, http.MethodPatch, fmt.Sprintf("%s/pulls/%d", repoPath(repoID), number), token, in, nil)
}

// Comment adds a comment to an issue or pull request.
func (c *Client) Comment(ctx context.Context, token string, repoID int64, number int, body string) error {
	in := map[string]string{"body": body}
	return c.api(ctx, http.MethodPost, fmt.Sprintf("%s/issues/%d/comments", repoPath(repoID), number), token, in, nil)
}

// OpenPull finds the open pull request from branch, if there is one. GitHub
// filters by owner:branch, so it needs the repository owner's current login.
func (c *Client) OpenPull(ctx context.Context, token string, repoID int64, owner, branch string) (*PullRequest, error) {
	q := url.Values{"head": {owner + ":" + branch}, "state": {"open"}}
	var list []PullRequest
	if err := c.api(ctx, http.MethodGet, repoPath(repoID)+"/pulls?"+q.Encode(), token, nil, &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil
	}
	return &list[0], nil
}
