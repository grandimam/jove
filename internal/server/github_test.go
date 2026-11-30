package server_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/github"
)

// fakeAppKey is the private key the fake GitHub hands out for the App, so
// the server can sign real App JWTs.
var fakeAppKey = func() string {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}()

// fakeRepos plays GitHub's installations and repositories:
//   - 100: aisha-k's personal account, "selected" repositories (aisha-k/notes)
//   - 200: the weekend-org organization, "all" repositories (weekend-org/recipe-app)
//
// GitHub user 1 (Aisha-K) can manage both; nobody else manages any.
func fakeRepos(t *testing.T, mux *http.ServeMux) {
	var mu sync.Mutex
	type inst struct {
		github.Installation
		repos map[string]github.Repo
	}
	nextID := int64(1000)
	newRepo := func(full string, private bool) github.Repo {
		nextID++
		return github.Repo{ID: nextID, FullName: full, Private: private, HTMLURL: "https://github.com/" + full, DefaultBranch: "main"}
	}
	insts := map[int64]*inst{}
	add := func(id int64, login, typ, selection string, repos ...string) {
		in := &inst{repos: map[string]github.Repo{}}
		in.ID, in.Account.Login, in.Account.ID, in.Account.Type, in.RepositorySelection = id, login, id*10, typ, selection
		for _, r := range repos {
			in.repos[strings.ToLower(r)] = newRepo(r, false)
		}
		insts[id] = in
	}
	add(100, "aisha-k", "User", "selected", "aisha-k/notes")
	add(200, "weekend-org", "Organization", "all", "weekend-org/recipe-app")
	existing := map[string]bool{"aisha-k/notes": true, "weekend-org/recipe-app": true}

	bearer := func(r *http.Request, prefix string) (string, bool) {
		return strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "+prefix)
	}
	instFor := func(r *http.Request) *inst {
		id, ok := bearer(r, "ghs_")
		if !ok {
			return nil
		}
		n, _ := strconv.ParseInt(id, 10, 64)
		return insts[n]
	}
	fail := func(w http.ResponseWriter, status int, msg string) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]string{"message": msg})
	}
	create := func(w http.ResponseWriter, account string, req github.NewRepo) {
		full := account + "/" + req.Name
		if existing[strings.ToLower(full)] {
			fail(w, http.StatusUnprocessableEntity, "name already exists on this account")
			return
		}
		existing[strings.ToLower(full)] = true
		rp := newRepo(full, req.Private)
		for _, in := range insts { // "all repositories" installations see new repos
			if strings.EqualFold(in.Account.Login, account) && in.RepositorySelection == "all" {
				in.repos[strings.ToLower(full)] = rp
			}
		}
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(rp)
	}

	mux.HandleFunc("POST /app/installations/{id}/access_tokens", func(w http.ResponseWriter, r *http.Request) {
		jwt, _ := bearer(r, "")
		if strings.Count(jwt, ".") != 2 {
			fail(w, http.StatusUnauthorized, "A JSON web token could not be decoded")
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"token": "ghs_" + r.PathValue("id"), "expires_at": time.Now().Add(time.Hour)})
	})
	mux.HandleFunc("GET /user/installations", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		list := []github.Installation{}
		if id, _ := bearer(r, "ghu_"); id == "1" {
			list = append(list, insts[100].Installation, insts[200].Installation)
		}
		json.NewEncoder(w).Encode(map[string]any{"total_count": len(list), "installations": list})
	})
	mux.HandleFunc("GET /installation/repositories", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		in := instFor(r)
		if in == nil {
			fail(w, http.StatusUnauthorized, "Bad credentials")
			return
		}
		repos := []github.Repo{}
		for _, rp := range in.repos {
			repos = append(repos, rp)
		}
		json.NewEncoder(w).Encode(map[string]any{"total_count": len(repos), "repositories": repos})
	})
	mux.HandleFunc("GET /repos/{owner}/{name}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		in := instFor(r)
		if in == nil {
			fail(w, http.StatusNotFound, "Not Found")
			return
		}
		rp, ok := in.repos[strings.ToLower(r.PathValue("owner")+"/"+r.PathValue("name"))]
		if !ok {
			fail(w, http.StatusNotFound, "Not Found")
			return
		}
		json.NewEncoder(w).Encode(rp)
	})
	mux.HandleFunc("POST /orgs/{org}/repos", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		in := instFor(r)
		if in == nil || !strings.EqualFold(in.Account.Login, r.PathValue("org")) {
			fail(w, http.StatusForbidden, "Resource not accessible by integration")
			return
		}
		var req github.NewRepo
		json.NewDecoder(r.Body).Decode(&req)
		create(w, in.Account.Login, req)
	})
	mux.HandleFunc("POST /user/repos", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if id, _ := bearer(r, "ghu_"); id != "1" {
			fail(w, http.StatusForbidden, "Resource not accessible by integration")
			return
		}
		var req github.NewRepo
		json.NewDecoder(r.Body).Decode(&req)
		create(w, "aisha-k", req)
	})
}

func decodeAs[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decoding %q: %v", body, err)
	}
	return v
}

func TestGitHubRepos(t *testing.T) {
	e := newAuthEnv(t)
	e.setUp()
	aisha := e.signIn(1, "/")
	expect := func(c *http.Client, method, path string, body any, want int) string {
		t.Helper()
		resp, out := e.do(c, method, path, body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, resp.StatusCode, out, want)
		}
		return out
	}
	expect(aisha, "POST", "/v1/groups", api.CreateGroupRequest{Handle: "weekend"}, http.StatusCreated)

	// Installations come from GitHub, through the person's own token.
	accounts := decodeAs[[]api.GitHubAccount](t, expect(aisha, "GET", "/v1/github/installations", nil, 200))
	if len(accounts) != 2 || accounts[1].Account != "weekend-org" || accounts[1].AccountType != "Organization" ||
		accounts[1].ManageURL != "https://github.com/organizations/weekend-org/settings/installations/200" {
		t.Fatalf("installations = %+v", accounts)
	}
	if resp, _ := e.do(browser(), "GET", "/v1/github/installations", nil); resp.StatusCode != 401 {
		t.Fatalf("anonymous installations: %d", resp.StatusCode)
	}

	// A group needs a linked account before it has repos; only installations
	// you can manage can be linked.
	expect(aisha, "GET", "/v1/groups/weekend/github/repos", nil, http.StatusConflict)
	expect(aisha, "PUT", "/v1/groups/weekend/github", api.LinkGitHubRequest{InstallationID: 999}, http.StatusForbidden)
	g := decodeAs[api.Group](t, expect(aisha, "PUT", "/v1/groups/weekend/github", api.LinkGitHubRequest{InstallationID: 200}, 200))
	if g.GitHub == nil || g.GitHub.Account != "weekend-org" {
		t.Fatalf("linked group = %+v", g.GitHub)
	}
	repos := decodeAs[[]api.Repo](t, expect(aisha, "GET", "/v1/groups/weekend/github/repos", nil, 200))
	if len(repos) != 1 || repos[0].FullName != "weekend-org/recipe-app" {
		t.Fatalf("repos = %+v", repos)
	}

	// Connect an existing repository while creating a project.
	p := decodeAs[api.Project](t, expect(aisha, "POST", "/v1/projects", api.CreateProjectRequest{
		Owner: "weekend", Name: "recipe-app", Repo: &api.ProjectRepoRequest{Connect: "weekend-org/recipe-app"},
	}, http.StatusCreated))
	if p.GitHubRepo != "weekend-org/recipe-app" || p.RepoURL != "https://github.com/weekend-org/recipe-app" || p.Warning != "" {
		t.Fatalf("connected project = %+v", p)
	}

	// Create a new one in the org.
	p = decodeAs[api.Project](t, expect(aisha, "POST", "/v1/projects", api.CreateProjectRequest{
		Owner: "weekend", Name: "api", Repo: &api.ProjectRepoRequest{Create: &api.NewRepoRequest{Name: "api", Private: true}},
	}, http.StatusCreated))
	if p.GitHubRepo != "weekend-org/api" || p.Warning != "" {
		t.Fatalf("created project = %+v", p)
	}

	// A taken name still creates the project, and says why the repo wasn't.
	p = decodeAs[api.Project](t, expect(aisha, "POST", "/v1/projects", api.CreateProjectRequest{
		Owner: "weekend", Name: "api-two", Repo: &api.ProjectRepoRequest{Create: &api.NewRepoRequest{Name: "api"}},
	}, http.StatusCreated))
	if p.GitHubRepo != "" || !strings.Contains(p.Warning, "name already exists") {
		t.Fatalf("taken name = %+v", p)
	}
	// It can be connected later, but only to repos jove can reach.
	out := expect(aisha, "PUT", "/v1/projects/weekend/api-two/repo", api.ProjectRepoRequest{Connect: "someone/else"}, http.StatusBadRequest)
	if !strings.Contains(out, "can't reach someone/else") || !strings.Contains(out, "installations/200") {
		t.Fatalf("unreachable repo: %s", out)
	}
	expect(aisha, "PUT", "/v1/projects/weekend/api-two/repo", api.ProjectRepoRequest{Create: &api.NewRepoRequest{Name: "bad name!"}}, http.StatusBadRequest)
	p = decodeAs[api.Project](t, expect(aisha, "PUT", "/v1/projects/weekend/api-two/repo", api.ProjectRepoRequest{Connect: "weekend-org/api"}, 200))
	if p.GitHubRepo != "weekend-org/api" {
		t.Fatalf("connected later = %+v", p)
	}
	projects := decodeAs[[]api.Project](t, expect(aisha, "GET", "/v1/projects?owner=weekend", nil, 200))
	if len(projects) != 3 || projects[0].GitHubRepo == "" {
		t.Fatalf("listed projects = %+v", projects)
	}

	// A personal account with selected repositories: the new repo is created
	// with the person's own token, and the warning says to add it to the app.
	expect(aisha, "PUT", "/v1/groups/weekend/github", api.LinkGitHubRequest{InstallationID: 100}, 200)
	p = decodeAs[api.Project](t, expect(aisha, "POST", "/v1/projects", api.CreateProjectRequest{
		Owner: "weekend", Name: "notes", Repo: &api.ProjectRepoRequest{Create: &api.NewRepoRequest{Name: "jove-notes"}},
	}, http.StatusCreated))
	if p.GitHubRepo != "aisha-k/jove-notes" || !strings.Contains(p.Warning, "can't reach it yet") {
		t.Fatalf("personal repo = %+v", p)
	}

	// Anonymous visitors can't touch any of it.
	if resp, _ := e.do(browser(), "PUT", "/v1/groups/weekend/github", api.LinkGitHubRequest{InstallationID: 100}); resp.StatusCode != 401 {
		t.Fatalf("anonymous link: %d", resp.StatusCode)
	}

	// Uninstalling the app on GitHub unlinks the group.
	body := []byte(`{"action":"deleted","installation":{"id":100,"account":{"login":"aisha-k","id":1000,"type":"User"}}}`)
	mac := hmac.New(sha256.New, []byte("whsec"))
	mac.Write(body)
	req, _ := http.NewRequest("POST", e.url+"/webhooks/github", bytes.NewReader(body))
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	req.Header.Set("X-GitHub-Event", "installation")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 204 {
		t.Fatalf("webhook: %v %v", resp, err)
	}
	g = decodeAs[api.Group](t, expect(aisha, "GET", "/v1/groups/weekend", nil, 200))
	if g.GitHub != nil {
		t.Fatalf("still linked after uninstall: %+v", g.GitHub)
	}
}

func TestGitHubInstalledReturns(t *testing.T) {
	e := newAuthEnv(t)
	e.setUp()
	aisha := e.signIn(1, "/")
	resp, _ := e.do(aisha, "GET", "/github/installed?installation_id=200&setup_action=install&state=%2Fweekend%3Fsettings%3Dgithub", nil)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/weekend?settings=github&installation_id=200" {
		t.Fatalf("installed: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, _ = e.do(aisha, "GET", "/github/installed?installation_id=200&state=https%3A%2F%2Fevil.example", nil)
	if resp.Header.Get("Location") != "/?installation_id=200" {
		t.Fatalf("foreign state honoured: %s", resp.Header.Get("Location"))
	}
	resp, _ = e.do(browser(), "GET", "/github/installed?installation_id=200", nil)
	if !strings.HasPrefix(resp.Header.Get("Location"), "/auth/github/login?return_to=") {
		t.Fatalf("signed-out install: %s", resp.Header.Get("Location"))
	}
}
