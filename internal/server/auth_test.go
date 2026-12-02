package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/client"
	"jove.run/jove/internal/github"
	"jove.run/jove/internal/secrets"
	"jove.run/jove/internal/server"
	"jove.run/jove/internal/store"
)

// fakeGitHub plays github.com for sign-in and the manifest flow. Codes look
// like "good-<user id>".
func fakeGitHub(t *testing.T) (*httptest.Server, *fakeGH) {
	users := map[string]github.User{
		"1": {ID: 1, Login: "Aisha-K", Name: "Aisha K", AvatarURL: "https://avatars.githubusercontent.com/u/1"},
		"2": {ID: 2, Login: "aisha-k", Name: "Another Aisha"}, // lowercases to a taken handle
		"3": {ID: 3, Login: "admin"},                          // a reserved handle
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		id, ok := strings.CutPrefix(r.Form.Get("code"), "good-")
		if !ok || r.Form.Get("client_secret") != "shh" {
			json.NewEncoder(w).Encode(map[string]string{"error": "bad_verification_code"})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": "ghu_" + id, "expires_in": 28800, "refresh_token": "ghr_" + id, "refresh_token_expires_in": 15897600,
		})
	})
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ghu_")
		u, ok := users[id]
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		json.NewEncoder(w).Encode(u)
	})
	mux.HandleFunc("POST /app-manifests/{code}/conversions", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("code") != "manifest-code" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"id": 42, "slug": "jove-test", "html_url": "https://github.com/apps/jove-test",
			"client_id": "Iv1.client", "client_secret": "shh", "webhook_secret": "whsec", "pem": fakeAppKey,
			"owner": map[string]string{"login": "aisha-k"},
		})
	})
	fake := fakeRepos(t, mux)
	mux.HandleFunc("/", fake.serveGit) // clones, for tests that host a real repository
	gh := httptest.NewServer(mux)
	t.Cleanup(gh.Close)
	return gh, fake
}

type authEnv struct {
	t     *testing.T
	url   string
	store *store.Store
	code  string // the setup code Init printed
	web   *http.Client
	gh    *fakeGH
	cfg   server.Config
	srv   atomic.Pointer[server.Server] // the server answering requests
}

// newAuthEnv starts a server with GitHub sign-in (no dev user) against the
// fake. Its background work (see run) isn't started.
func newAuthEnv(t *testing.T, opts ...func(*server.Config)) *authEnv {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, _ := secrets.New(bytes.Repeat([]byte{7}, 32))
	gh, fake := fakeGitHub(t)

	e := &authEnv{t: t, store: st, web: browser(), gh: fake}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { e.srv.Load().ServeHTTP(w, r) }))
	t.Cleanup(ts.Close)
	e.url = ts.URL
	e.cfg = server.Config{
		Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), PublicURL: ts.URL, Secrets: box,
		GitHub: &github.Client{WebBase: gh.URL, APIBase: gh.URL, HTTP: http.DefaultClient},
	}
	for _, o := range opts {
		o(&e.cfg)
	}
	srv := server.New(e.cfg)
	if e.code, err = srv.Init(ctx); err != nil {
		t.Fatal(err)
	}
	e.srv.Store(srv)
	return e
}

// run starts the serving server's background work (lease sweeper and pull
// request publisher), with publishBackoff between tries at opening a pull
// request. The returned func stops it and waits; so does the test's end.
func (e *authEnv) run(publishBackoff time.Duration) (stop func()) {
	srv := e.srv.Load()
	server.SetPublishBackoff(srv, publishBackoff)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.Run(ctx)
	}()
	stop = func() { cancel(); <-done }
	e.t.Cleanup(stop)
	return stop
}

// restart replaces the server with a new one on the same database, as if
// the process had restarted. Its background work isn't started.
func (e *authEnv) restart() {
	e.t.Helper()
	srv := server.New(e.cfg)
	if _, err := srv.Init(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	e.srv.Store(srv)
}

// browser is an HTTP client that keeps cookies and doesn't follow redirects.
func browser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// do sends a request as the browser would, with the client header.
func (e *authEnv) do(c *http.Client, method, path string, body any) (*http.Response, string) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.url+path, rd)
	req.Header.Set(api.ClientHeader, "web")
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func (e *authEnv) status(c *http.Client) api.AuthStatus {
	e.t.Helper()
	_, body := e.do(c, "GET", "/v1/auth/status", nil)
	var st api.AuthStatus
	if err := json.Unmarshal([]byte(body), &st); err != nil {
		e.t.Fatalf("status: %v %q", err, body)
	}
	return st
}

// setUp connects the GitHub App through the real flow.
func (e *authEnv) setUp() {
	e.t.Helper()
	b := browser()
	if resp, _ := e.do(b, "POST", "/v1/setup/verify", api.SetupVerifyRequest{Code: e.code}); resp.StatusCode != 204 {
		e.t.Fatalf("verify: %d", resp.StatusCode)
	}
	_, body := e.do(b, "POST", "/v1/setup/manifest", api.SetupManifestRequest{Name: "jove-test"})
	var m api.SetupManifest
	json.Unmarshal([]byte(body), &m)
	action, _ := url.Parse(m.Action)
	resp, _ := e.do(b, "GET", "/setup/github/created?code=manifest-code&state="+action.Query().Get("state"), nil)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/?setup=done" {
		e.t.Fatalf("created: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}

// signIn runs the GitHub sign-in as GitHub user id, returning the browser.
func (e *authEnv) signIn(id int, returnTo string) *http.Client {
	e.t.Helper()
	b := browser()
	resp, _ := e.do(b, "GET", "/auth/github/login?return_to="+url.QueryEscape(returnTo), nil)
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusFound || loc.Path != "/login/oauth/authorize" || loc.Query().Get("client_id") != "Iv1.client" ||
		loc.Query().Get("redirect_uri") != e.url+"/auth/github/callback" {
		e.t.Fatalf("login redirect: %d %s", resp.StatusCode, loc)
	}
	resp, body := e.do(b, "GET", fmt.Sprintf("/auth/github/callback?code=good-%d&state=%s", id, loc.Query().Get("state")), nil)
	if resp.StatusCode != http.StatusFound {
		e.t.Fatalf("callback: %d %s", resp.StatusCode, body)
	}
	want := returnTo
	if !strings.HasPrefix(want, "/") || strings.HasPrefix(want, "//") {
		want = "/" // only paths on this site are honoured
	}
	if resp.Header.Get("Location") != want {
		e.t.Fatalf("callback sent us to %q, want %q", resp.Header.Get("Location"), want)
	}
	return b
}

func (e *authEnv) me(c *http.Client) (int, api.Me) {
	e.t.Helper()
	resp, body := e.do(c, "GET", "/v1/me", nil)
	var m api.Me
	json.Unmarshal([]byte(body), &m)
	return resp.StatusCode, m
}

func TestSetup(t *testing.T) {
	e := newAuthEnv(t)
	b := browser()
	if st := e.status(b); st.Configured || st.SignedIn || st.Dev {
		t.Fatalf("fresh status = %+v", st)
	}
	if len(e.code) != 14 {
		t.Fatalf("setup code %q", e.code)
	}
	if resp, _ := e.do(b, "GET", "/auth/github/login", nil); resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/setup" {
		t.Fatalf("sign-in before setup should go to /setup: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ := e.do(b, "POST", "/v1/setup/manifest", api.SetupManifestRequest{Name: "x"}); resp.StatusCode != 403 {
		t.Fatalf("manifest before verify: %d", resp.StatusCode)
	}
	if resp, _ := e.do(b, "POST", "/v1/setup/verify", api.SetupVerifyRequest{Code: "WRON-GCOD-E000"}); resp.StatusCode != 403 {
		t.Fatalf("wrong code: %d", resp.StatusCode)
	}
	// Codes are forgiving about case and spaces.
	if resp, _ := e.do(b, "POST", "/v1/setup/verify", api.SetupVerifyRequest{Code: " " + strings.ToLower(e.code)}); resp.StatusCode != 204 {
		t.Fatalf("right code: %d", resp.StatusCode)
	}
	_, body := e.do(b, "POST", "/v1/setup/manifest", api.SetupManifestRequest{Name: "jove-test", Org: "acme"})
	var m api.SetupManifest
	json.Unmarshal([]byte(body), &m)
	var manifest github.Manifest
	json.Unmarshal([]byte(m.Manifest), &manifest)
	if !strings.Contains(m.Action, "/organizations/acme/settings/apps/new?state=") || manifest.Name != "jove-test" ||
		manifest.CallbackURLs[0] != e.url+"/auth/github/callback" || manifest.DefaultPermissions["administration"] != "write" ||
		manifest.DefaultPermissions["email_addresses"] != "" { // GitHub rejects account permissions in manifests
		t.Fatalf("manifest = %s / %+v", m.Action, manifest)
	}
	if resp, _ := e.do(b, "POST", "/v1/setup/manifest", api.SetupManifestRequest{Name: strings.Repeat("x", 40)}); resp.StatusCode != 400 {
		t.Fatalf("long name: %d", resp.StatusCode)
	}

	// A wrong state is refused; the right one stores the App.
	if resp, _ := e.do(b, "GET", "/setup/github/created?code=manifest-code&state=forged", nil); resp.StatusCode != 400 {
		t.Fatalf("forged state: %d", resp.StatusCode)
	}
	e.setUp()
	st := e.status(b)
	if !st.Configured || st.AppSlug != "jove-test" || st.InstallURL != "https://github.com/apps/jove-test/installations/new" {
		t.Fatalf("status after setup = %+v", st)
	}
	if resp, _ := e.do(b, "POST", "/v1/setup/verify", api.SetupVerifyRequest{Code: e.code}); resp.StatusCode != 409 {
		t.Fatalf("setup again: %d", resp.StatusCode)
	}
}

func TestSignIn(t *testing.T) {
	e := newAuthEnv(t)
	e.setUp()

	anon := browser()
	if code, _ := e.me(anon); code != 401 {
		t.Fatalf("anonymous /v1/me: %d", code)
	}
	// Reads are open, but signed-out visitors only ever see public groups.
	if resp, body := e.do(anon, "GET", "/v1/groups", nil); resp.StatusCode != 200 || strings.TrimSpace(body) != "[]" {
		t.Fatalf("anonymous /v1/groups: %d %s", resp.StatusCode, body)
	}
	if resp, body := e.do(anon, "POST", "/v1/groups", api.CreateGroupRequest{Handle: "drive-by"}); resp.StatusCode != 401 || !strings.Contains(body, api.CodeSignInRequired) {
		t.Fatalf("anonymous write: %d %s", resp.StatusCode, body)
	}
	if resp, _ := e.do(anon, "GET", "/v1/health", nil); resp.StatusCode != 200 {
		t.Fatalf("health: %d", resp.StatusCode)
	}

	aisha := e.signIn(1, "/weekend-hackers")
	code, me := e.me(aisha)
	if code != 200 || me.Handle != "aisha-k" || me.GitHubLogin != "Aisha-K" || me.DisplayName != "Aisha K" || me.AvatarURL == "" {
		t.Fatalf("me = %d %+v", code, me)
	}
	if !e.status(aisha).SignedIn {
		t.Fatal("status says signed out")
	}
	again := e.signIn(1, "")
	if _, me2 := e.me(again); me2.Handle != "aisha-k" {
		t.Fatalf("second sign-in made a new user: %+v", me2)
	}
	if _, other := e.me(e.signIn(2, "")); other.Handle != "aisha-k-2" {
		t.Fatalf("colliding login got %q", other.Handle)
	}
	if _, admin := e.me(e.signIn(3, "")); admin.Handle != "admin-2" {
		t.Fatalf("reserved login got %q", admin.Handle)
	}

	// Someone else's redirect target is ignored.
	evil := e.signIn(1, "//evil.example")
	if _, m := e.me(evil); m.Handle != "aisha-k" {
		t.Fatal("sign-in with a bad return_to failed")
	}

	// A forged state is refused.
	b := browser()
	e.do(b, "GET", "/auth/github/login", nil)
	if resp, _ := e.do(b, "GET", "/auth/github/callback?code=good-1&state=forged", nil); resp.StatusCode != 400 {
		t.Fatalf("forged state: %d", resp.StatusCode)
	}

	// Cookie-authenticated writes need the client header (CSRF).
	req, _ := http.NewRequest("POST", e.url+"/v1/groups", strings.NewReader(`{"handle":"g"}`))
	resp, err := aisha.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("write without the client header: %d", resp.StatusCode)
	}
	resp, body := e.do(aisha, "POST", "/v1/groups", api.CreateGroupRequest{Handle: "weekend-hackers"})
	if resp.StatusCode != 201 || !strings.Contains(body, `"primary_owner":"aisha-k"`) {
		t.Fatalf("create group: %d %s", resp.StatusCode, body)
	}
	e.do(aisha, "POST", "/v1/projects", api.CreateProjectRequest{Owner: "weekend-hackers", Name: "recipe-app"})
	if resp, _ := e.do(anon, "GET", "/v1/projects/weekend-hackers/recipe-app/tasks", nil); resp.StatusCode != 404 {
		t.Fatalf("anonymous read of a private board: %d", resp.StatusCode)
	}
	e.do(aisha, "PATCH", "/v1/groups/weekend-hackers", map[string]string{"visibility": "public"})
	if resp, _ := e.do(anon, "GET", "/v1/projects/weekend-hackers/recipe-app/tasks", nil); resp.StatusCode != 200 {
		t.Fatalf("anonymous read of a public board: %d", resp.StatusCode)
	}
	if resp, _ := e.do(anon, "POST", "/v1/groups/weekend-hackers/join", nil); resp.StatusCode != 401 {
		t.Fatalf("anonymous join: %d", resp.StatusCode)
	}
	_, body = e.do(anon, "GET", "/v1/explore/groups", nil)
	if !strings.Contains(body, `"handle":"weekend-hackers"`) {
		t.Fatalf("explore: %s", body)
	}

	if resp, _ := e.do(aisha, "POST", "/auth/logout", nil); resp.StatusCode != 204 {
		t.Fatalf("logout: %d", resp.StatusCode)
	}
	if code, _ := e.me(aisha); code != 401 {
		t.Fatalf("after logout: %d", code)
	}
}

func TestDeviceLogin(t *testing.T) {
	ctx := context.Background()
	e := newAuthEnv(t)
	e.setUp()
	aisha := e.signIn(1, "")
	c := client.New(e.url)

	d, err := c.StartLogin(ctx, "jove CLI on test")
	if err != nil || !strings.HasSuffix(d.VerificationURIComplete, "/activate?code="+d.UserCode) {
		t.Fatalf("start = %+v, %v", d, err)
	}
	_, err = c.FinishLogin(ctx, d.DeviceCode)
	if !client.HasCode(err, api.CodePending) {
		t.Fatalf("before approval: %v", err)
	}
	_, body := e.do(aisha, "GET", "/v1/auth/device/"+d.UserCode, nil)
	if !strings.Contains(body, "jove CLI on test") {
		t.Fatalf("device info: %s", body)
	}
	if resp, _ := e.do(aisha, "POST", "/v1/auth/device/"+strings.ToLower(strings.ReplaceAll(d.UserCode, "-", ""))+"/approve", nil); resp.StatusCode != 204 {
		t.Fatalf("approve: %d", resp.StatusCode)
	}
	tok, err := c.FinishLogin(ctx, d.DeviceCode)
	if err != nil || !strings.HasPrefix(tok.Token, "jt_") || tok.Handle != "aisha-k" {
		t.Fatalf("token = %+v, %v", tok, err)
	}
	if _, err := c.FinishLogin(ctx, d.DeviceCode); err == nil {
		t.Fatal("a login code was redeemed twice")
	}

	cli := c.WithToken(tok.Token)
	if me, err := cli.Me(ctx); err != nil || me.Handle != "aisha-k" {
		t.Fatalf("me with token = %+v, %v", me, err)
	}
	if _, err := cli.CreateGroup(ctx, api.CreateGroupRequest{Handle: "from-cli"}); err != nil {
		t.Fatalf("token writes don't need the client header: %v", err)
	}
	if err := cli.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = cli.Me(ctx)
	wantStatus(t, err, http.StatusUnauthorized, api.CodeSignInRequired)

	// Denied logins never produce a token.
	d2, _ := c.StartLogin(ctx, "suspicious")
	e.do(aisha, "POST", "/v1/auth/device/"+d2.UserCode+"/deny", nil)
	_, err = c.FinishLogin(ctx, d2.DeviceCode)
	wantStatus(t, err, http.StatusForbidden, api.CodeForbidden)
	if resp, _ := e.do(browser(), "POST", "/v1/auth/device/"+d2.UserCode+"/approve", nil); resp.StatusCode != 401 {
		t.Fatalf("anonymous approve: %d", resp.StatusCode)
	}
}

func TestWebAppLoadsSignedOut(t *testing.T) {
	e := newAuthEnv(t, func(c *server.Config) {
		c.Web = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("app:" + r.URL.Path)) })
	})
	b := browser()
	if resp, body := e.do(b, "GET", "/weekend-hackers/recipe-app", nil); resp.StatusCode != 200 || body != "app:/weekend-hackers/recipe-app" {
		t.Fatalf("page: %d %q", resp.StatusCode, body)
	}
	if resp, _ := e.do(b, "HEAD", "/favicon.svg", nil); resp.StatusCode != 200 {
		t.Fatalf("HEAD page: %d", resp.StatusCode)
	}
	if resp, body := e.do(b, "GET", "/v1/nope", nil); resp.StatusCode != 404 || !strings.Contains(body, api.CodeNotFound) {
		t.Fatalf("unknown API path signed out: %d %q", resp.StatusCode, body)
	}
	if resp, _ := e.do(b, "GET", "/v1/me", nil); resp.StatusCode != 401 {
		t.Fatalf("/v1/me signed out: %d", resp.StatusCode)
	}
}

func TestSetupCodeSurvivesRestarts(t *testing.T) {
	ctx := context.Background()
	st, _ := store.Open(ctx, ":memory:")
	t.Cleanup(func() { st.Close() })
	box, _ := secrets.New(bytes.Repeat([]byte{9}, 32))
	boot := func() string {
		code, err := server.New(server.Config{Store: st, Secrets: box, PublicURL: "http://x"}).Init(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	first := boot()
	if again := boot(); again != first || first == "" {
		t.Fatalf("setup code changed across restarts: %q then %q", first, again)
	}
}

// The desktop app starts the server with a setup code file, so it can fill
// the code in: it holds the code until GitHub is connected, readable only
// by its owner, and goes away once setup is done and on later starts.
func TestSetupCodeFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "setup-code")
	e := newAuthEnv(t, func(c *server.Config) { c.SetupCodeFile = path })
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("setup code file mode %v, want 0600", info.Mode().Perm())
	}
	if data, _ := os.ReadFile(path); strings.TrimSpace(string(data)) != e.code {
		t.Fatalf("setup code file holds %q, want %q", data, e.code)
	}

	e.setUp()
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("setup code file after setup: %v", err)
	}

	// A file left from before (say the server was killed mid-setup on
	// another run) is cleared on the next start once GitHub is connected.
	os.WriteFile(path, []byte("stale\n"), 0o600)
	e.restart()
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stale setup code file after restart: %v", err)
	}
}
