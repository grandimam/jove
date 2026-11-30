// Package github is the small slice of GitHub's API jove uses: the App
// manifest flow, user sign-in (OAuth for GitHub Apps), and webhooks.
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
	"strings"
	"time"
)

// Client talks to github.com. The base URLs are fields so tests can point
// them at a fake.
type Client struct {
	WebBase string // https://github.com
	APIBase string // https://api.github.com
	HTTP    *http.Client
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
}

func (e *Error) Error() string { return fmt.Sprintf("github: %d %s", e.Status, e.Message) }

func (c *Client) api(ctx context.Context, method, path, token string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.APIBase+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
		}
		json.NewDecoder(resp.Body).Decode(&e)
		return &Error{Status: resp.StatusCode, Message: e.Message}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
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
func (c *Client) InstallationToken(ctx context.Context, appJWT string, id int64) (string, time.Time, error) {
	var resp struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	err := c.api(ctx, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", id), appJWT, nil, &resp)
	return resp.Token, resp.ExpiresAt, err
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

// GetRepo fetches a repository with the given token.
func (c *Client) GetRepo(ctx context.Context, token, fullName string) (Repo, error) {
	var r Repo
	return r, c.api(ctx, http.MethodGet, "/repos/"+fullName, token, nil, &r)
}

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
