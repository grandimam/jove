package server_test

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"jove.run/jove/internal/github"
)

// fakeGH plays GitHub's installations, repositories, git data and pull
// requests:
//   - installation 100: aisha-k's personal account, "selected" repositories (aisha-k/notes)
//   - installation 200: the weekend-org organization, "all" repositories (weekend-org/recipe-app)
//
// GitHub user 1 (Aisha-K) can manage both; nobody else manages any.
//
// Installation tokens are "ghs_<installation>"; tokens scoped to one
// repository with contents: read are "ghs_<installation>_ro_<repo id>" and
// can only read that repository. Every repository starts with one commit on
// main holding README.md, old.txt and scripts/build.sh (executable).
type fakeGH struct {
	t      *testing.T
	mu     sync.Mutex
	nextID int64
	insts  map[int64]*fakeInst
	exists map[string]bool     // every repository name taken, lowercase
	git    map[string]*fakeGit // by lowercase owner/name
	scoped []github.TokenScope // scoped token requests, in order
	fails  map[string]*fakeFail
	calls  map[string]int         // requests per endpoint name
	when   map[string][]time.Time // when each endpoint's requests came

	gitRoot string   // real bare repositories served over HTTP, as <root>/<owner>/<name>.git
	gitAuth []string // the Authorization header of each git request

	workflows bool // installations granted the app the Workflows permission
	hidePerms bool // installation tokens come without their permissions
}

type fakeInst struct {
	github.Installation
	repos map[string]github.Repo // lowercase owner/name
}

type fakeGit struct {
	repo     github.Repo
	blobs    map[string][]byte
	trees    map[string]map[string]fakeEntry // tree SHA → path → entry
	commits  map[string]fakeCommit
	refs     map[string]string // "heads/main" → commit SHA
	pulls    []*fakePull
	treeReqs [][]map[string]any // the tree entries each create-tree call sent, as JSON
	base     string             // the first commit on main
}

type fakeEntry struct{ mode, sha string }

type fakeCommit struct {
	tree    string
	parents []string
	message string
}

type fakePull struct {
	Number                  int
	Title, Body, Head, Base string
	State                   string // open or closed
	Merged                  bool
	MergedBy                int64 // the GitHub user who merged it
	Comments                []string
}

type fakeFail struct {
	status int
	times  int // -1: until cleared
	msg    string
	header http.Header
}

// failNext makes the next times calls to endpoint answer status (times -1:
// every call until clearFail). Endpoints are named like "POST blobs"; see
// the handlers below.
func (f *fakeGH) failNext(endpoint string, status, times int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fails[endpoint] = &fakeFail{status: status, times: times, msg: "simulated failure"}
}

// rateLimitNext makes the next times calls to endpoint answer as GitHub does
// over its secondary rate limit, saying to retry after retryAfter seconds.
func (f *fakeGH) rateLimitNext(endpoint string, times int, retryAfter string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fails[endpoint] = &fakeFail{
		status: http.StatusForbidden, times: times,
		msg:    "You have exceeded a secondary rate limit. Please wait a few minutes before you try again.",
		header: http.Header{"Retry-After": {retryAfter}, "X-Ratelimit-Remaining": {"4990"}},
	}
}

// grantWorkflows has every installation grant the app the Workflows
// permission, which jove's doesn't ask for.
func (f *fakeGH) grantWorkflows() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.workflows = true
}

// hidePermissions leaves the permissions out of new installation tokens.
func (f *fakeGH) hidePermissions() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hidePerms = true
}

// callTimes is when each request to endpoint came.
func (f *fakeGH) callTimes(endpoint string) []time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.when[endpoint])
}

func (f *fakeGH) clearFail(endpoint string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.fails, endpoint)
}

func (f *fakeGH) count(endpoint string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[endpoint]
}

// callCounts is how many requests each endpoint has had.
func (f *fakeGH) callCounts() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.calls)
}

// repo returns a repository's git data; hold f.mu while using it.
func (f *fakeGH) repo(full string) *fakeGit { return f.git[strings.ToLower(full)] }

// baseSHA is the commit a fresh clone of the repository has.
func (f *fakeGH) baseSHA(full string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.repo(full).base
}

// repoID is GitHub's id for a repository.
func (f *fakeGH) repoID(full string) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.repo(full).repo.ID
}

// rename renames a repository on GitHub, keeping its id. Its old name is
// gone at once: nothing redirects.
func (f *fakeGH) rename(old, full string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	g := f.repo(old)
	delete(f.git, strings.ToLower(old))
	delete(f.exists, strings.ToLower(old))
	g.repo.FullName, g.repo.HTMLURL = full, "https://github.com/"+full
	f.git[strings.ToLower(full)] = g
	f.exists[strings.ToLower(full)] = true
	for _, in := range f.insts {
		if _, ok := in.repos[strings.ToLower(old)]; ok {
			delete(in.repos, strings.ToLower(old))
			in.repos[strings.ToLower(full)] = g.repo
		}
	}
}

// inspect runs fn on a repository's git data, holding the lock.
func (f *fakeGH) inspect(full string, fn func(g *fakeGit)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f.repo(full))
}

// setPull changes a pull request on GitHub, as someone working there
// would: state is open or closed, and merged (by the user with GitHub id
// by) implies closed.
func (f *fakeGH) setPull(full string, number int, state string, merged bool, by int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.repo(full).pulls {
		if p.Number == number {
			p.State, p.Merged, p.MergedBy = state, merged, by
			return
		}
	}
	f.t.Fatalf("no pull request #%d in %s", number, full)
}

// scopedRequests is what the server asked for in scoped tokens.
func (f *fakeGH) scopedRequests() []github.TokenScope {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.scoped)
}

func gitSHA(parts ...string) string {
	h := sha1.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func blobSHA(content []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(content))
	h.Write(content)
	return hex.EncodeToString(h.Sum(nil))
}

func (g *fakeGit) putTree(files map[string]fakeEntry) string {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	var b strings.Builder
	for _, p := range paths {
		fmt.Fprintf(&b, "%s %s %s\n", files[p].mode, p, files[p].sha)
	}
	sha := gitSHA("tree", b.String())
	g.trees[sha] = files
	return sha
}

// workflowChange finds a workflow file that commit changes from its parent:
// GitHub won't let an app without the Workflows permission put that on a
// branch.
func (g *fakeGit) workflowChange(commit string) string {
	c := g.commits[commit]
	if len(c.parents) == 0 {
		return ""
	}
	now, before := g.trees[c.tree], g.trees[g.commits[c.parents[0]].tree]
	for _, files := range []map[string]fakeEntry{now, before} {
		for p := range files {
			if strings.HasPrefix(p, ".github/workflows/") && now[p] != before[p] {
				return p
			}
		}
	}
	return ""
}

func (f *fakeGH) newRepo(full string, private bool) github.Repo {
	f.nextID++
	rp := github.Repo{ID: f.nextID, FullName: full, Private: private, HTMLURL: "https://github.com/" + full, DefaultBranch: "main"}
	g := &fakeGit{
		repo: rp, blobs: map[string][]byte{}, trees: map[string]map[string]fakeEntry{},
		commits: map[string]fakeCommit{}, refs: map[string]string{},
	}
	files := map[string]fakeEntry{}
	for path, file := range map[string]struct{ mode, content string }{
		"README.md":        {"100644", "# " + full + "\n"},
		"old.txt":          {"100644", "remove me\n"},
		"scripts/build.sh": {"100755", "#!/bin/sh\ngo build\n"},
	} {
		sha := blobSHA([]byte(file.content))
		g.blobs[sha] = []byte(file.content)
		files[path] = fakeEntry{file.mode, sha}
	}
	tree := g.putTree(files)
	g.base = gitSHA("commit", tree, "initial")
	g.commits[g.base] = fakeCommit{tree: tree, message: "Initial commit"}
	g.refs["heads/main"] = g.base
	f.git[strings.ToLower(full)] = g
	f.exists[strings.ToLower(full)] = true
	return rp
}

func fakeRepos(t *testing.T, mux *http.ServeMux) *fakeGH {
	f := &fakeGH{
		t: t, nextID: 1000, insts: map[int64]*fakeInst{}, exists: map[string]bool{},
		git: map[string]*fakeGit{}, fails: map[string]*fakeFail{}, calls: map[string]int{}, when: map[string][]time.Time{},
	}
	add := func(id int64, login, typ, selection string, repos ...string) {
		in := &fakeInst{repos: map[string]github.Repo{}}
		in.ID, in.Account.Login, in.Account.ID, in.Account.Type, in.RepositorySelection = id, login, id*10, typ, selection
		for _, r := range repos {
			in.repos[strings.ToLower(r)] = f.newRepo(r, false)
		}
		f.insts[id] = in
	}
	add(100, "aisha-k", "User", "selected", "aisha-k/notes")
	add(200, "weekend-org", "Organization", "all", "weekend-org/recipe-app")

	bearer := func(r *http.Request, prefix string) (string, bool) {
		return strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "+prefix)
	}
	// auth finds the installation a token belongs to, and the one repository
	// it's limited to if it's a scoped token.
	auth := func(r *http.Request) (*fakeInst, int64) {
		tok, ok := bearer(r, "ghs_")
		if !ok {
			return nil, 0
		}
		inst, scoped, _ := strings.Cut(tok, "_ro_")
		n, _ := strconv.ParseInt(inst, 10, 64)
		repo, _ := strconv.ParseInt(scoped, 10, 64)
		return f.insts[n], repo
	}
	fail := func(w http.ResponseWriter, status int, msg string) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]string{"message": msg})
	}
	reply := func(w http.ResponseWriter, status int, v any) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	// handle registers an endpoint under a name tests use with failNext; it
	// runs holding f.mu, after any failure a test asked for.
	handle := func(pattern, name string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.calls[name]++
			f.when[name] = append(f.when[name], time.Now())
			if fl := f.fails[name]; fl != nil {
				if fl.times > 0 {
					fl.times--
				}
				if fl.times == 0 {
					delete(f.fails, name)
				}
				maps.Copy(w.Header(), fl.header)
				fail(w, fl.status, fl.msg)
				return
			}
			h(w, r)
		})
	}
	// byID finds the repository /repositories/{id} names among those an
	// installation reaches.
	byID := func(in *fakeInst, r *http.Request) (github.Repo, bool) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		for _, rp := range in.repos {
			if rp.ID == id {
				return rp, true
			}
		}
		return github.Repo{}, false
	}
	// writable finds the repository a write goes to, by its id (jove never
	// writes by name, which a rename changes): a full installation token for
	// an installation that reaches it.
	writable := func(w http.ResponseWriter, r *http.Request) *fakeGit {
		in, scoped := auth(r)
		if in == nil {
			fail(w, http.StatusUnauthorized, "Bad credentials")
			return nil
		}
		rp, ok := byID(in, r)
		if !ok {
			fail(w, http.StatusNotFound, "Not Found")
			return nil
		}
		if scoped != 0 {
			fail(w, http.StatusForbidden, "Resource not accessible by integration")
			return nil
		}
		return f.repo(rp.FullName)
	}
	create := func(w http.ResponseWriter, account string, req github.NewRepo) {
		full := account + "/" + req.Name
		if f.exists[strings.ToLower(full)] {
			fail(w, http.StatusUnprocessableEntity, "name already exists on this account")
			return
		}
		rp := f.newRepo(full, req.Private)
		for _, in := range f.insts { // "all repositories" installations see new repos
			if strings.EqualFold(in.Account.Login, account) && in.RepositorySelection == "all" {
				in.repos[strings.ToLower(full)] = rp
			}
		}
		reply(w, http.StatusCreated, rp)
	}

	// Tokens: a full one with no body; with a body, one scoped to what it
	// asks for. jove only ever asks for one repository's contents, read-only.
	handle("POST /app/installations/{id}/access_tokens", "POST access_tokens", func(w http.ResponseWriter, r *http.Request) {
		jwt, _ := bearer(r, "")
		if strings.Count(jwt, ".") != 2 {
			fail(w, http.StatusUnauthorized, "A JSON web token could not be decoded")
			return
		}
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		in := f.insts[id]
		if in == nil {
			fail(w, http.StatusNotFound, "Not Found")
			return
		}
		expires := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
		var scope github.TokenScope
		if r.ContentLength == 0 || json.NewDecoder(r.Body).Decode(&scope) != nil {
			resp := map[string]any{"token": fmt.Sprintf("ghs_%d", id), "expires_at": expires}
			if !f.hidePerms {
				perms := map[string]string{"administration": "write", "contents": "write", "metadata": "read", "pull_requests": "write"}
				if f.workflows {
					perms["workflows"] = "write"
				}
				resp["permissions"] = perms
			}
			reply(w, http.StatusCreated, resp)
			return
		}
		f.scoped = append(f.scoped, scope)
		if len(scope.RepositoryIDs) != 1 || len(scope.Permissions) != 1 || scope.Permissions["contents"] != "read" {
			f.t.Errorf("scoped token asked for %+v; want one repository with contents: read", scope)
			fail(w, http.StatusUnprocessableEntity, "jove should only ask for read access to one repository")
			return
		}
		if fl := f.fails["POST scoped token"]; fl != nil {
			if fl.times > 0 {
				fl.times--
			}
			if fl.times == 0 {
				delete(f.fails, "POST scoped token")
			}
			fail(w, fl.status, "simulated failure")
			return
		}
		for _, rp := range in.repos {
			if rp.ID == scope.RepositoryIDs[0] {
				reply(w, http.StatusCreated, map[string]any{
					"token": fmt.Sprintf("ghs_%d_ro_%d", id, rp.ID), "expires_at": expires,
					"permissions":          map[string]string{"contents": "read", "metadata": "read"},
					"repository_selection": "selected", "repositories": []github.Repo{rp},
				})
				return
			}
		}
		fail(w, http.StatusUnprocessableEntity, "There is at least one repository that does not exist or is not accessible to the parent installation.")
	})
	handle("GET /user/installations", "GET user installations", func(w http.ResponseWriter, r *http.Request) {
		list := []github.Installation{}
		if id, _ := bearer(r, "ghu_"); id == "1" {
			list = append(list, f.insts[100].Installation, f.insts[200].Installation)
		}
		json.NewEncoder(w).Encode(map[string]any{"total_count": len(list), "installations": list})
	})
	handle("GET /installation/repositories", "GET installation repos", func(w http.ResponseWriter, r *http.Request) {
		in, scoped := auth(r)
		if in == nil || scoped != 0 {
			fail(w, http.StatusUnauthorized, "Bad credentials")
			return
		}
		repos := []github.Repo{}
		for _, rp := range in.repos {
			repos = append(repos, rp)
		}
		json.NewEncoder(w).Encode(map[string]any{"total_count": len(repos), "repositories": repos})
	})
	handle("GET /repos/{owner}/{name}", "GET repo", func(w http.ResponseWriter, r *http.Request) {
		in, scoped := auth(r)
		if in == nil {
			fail(w, http.StatusNotFound, "Not Found")
			return
		}
		rp, ok := in.repos[strings.ToLower(r.PathValue("owner")+"/"+r.PathValue("name"))]
		if !ok || scoped != 0 && scoped != rp.ID {
			fail(w, http.StatusNotFound, "Not Found")
			return
		}
		json.NewEncoder(w).Encode(rp)
	})
	handle("GET /repositories/{id}", "GET repo", func(w http.ResponseWriter, r *http.Request) {
		in, scoped := auth(r)
		if in == nil {
			fail(w, http.StatusNotFound, "Not Found")
			return
		}
		rp, ok := byID(in, r)
		if !ok || scoped != 0 && scoped != rp.ID {
			fail(w, http.StatusNotFound, "Not Found")
			return
		}
		json.NewEncoder(w).Encode(rp)
	})
	handle("POST /orgs/{org}/repos", "POST org repos", func(w http.ResponseWriter, r *http.Request) {
		in, scoped := auth(r)
		if in == nil || scoped != 0 || !strings.EqualFold(in.Account.Login, r.PathValue("org")) {
			fail(w, http.StatusForbidden, "Resource not accessible by integration")
			return
		}
		var req github.NewRepo
		json.NewDecoder(r.Body).Decode(&req)
		create(w, in.Account.Login, req)
	})
	handle("POST /user/repos", "POST user repos", func(w http.ResponseWriter, r *http.Request) {
		if id, _ := bearer(r, "ghu_"); id != "1" {
			fail(w, http.StatusForbidden, "Resource not accessible by integration")
			return
		}
		var req github.NewRepo
		json.NewDecoder(r.Body).Decode(&req)
		create(w, "aisha-k", req)
	})

	// Git data.
	handle("POST /repositories/{id}/git/blobs", "POST blobs", func(w http.ResponseWriter, r *http.Request) {
		g := writable(w, r)
		if g == nil {
			return
		}
		var req struct{ Content, Encoding string }
		json.NewDecoder(r.Body).Decode(&req)
		content, err := base64.StdEncoding.DecodeString(req.Content)
		if req.Encoding != "base64" || err != nil {
			fail(w, http.StatusUnprocessableEntity, "Invalid request: content is not valid Base64")
			return
		}
		sha := blobSHA(content)
		g.blobs[sha] = content
		reply(w, http.StatusCreated, map[string]string{"sha": sha, "url": "https://api.github.com/blobs/" + sha})
	})
	handle("GET /repositories/{id}/git/commits/{sha}", "GET commit", func(w http.ResponseWriter, r *http.Request) {
		g := writable(w, r)
		if g == nil {
			return
		}
		c, ok := g.commits[r.PathValue("sha")]
		if !ok {
			fail(w, http.StatusNotFound, "Not Found")
			return
		}
		reply(w, http.StatusOK, map[string]any{"sha": r.PathValue("sha"), "tree": map[string]string{"sha": c.tree}, "message": c.message})
	})
	handle("POST /repositories/{id}/git/trees", "POST trees", func(w http.ResponseWriter, r *http.Request) {
		g := writable(w, r)
		if g == nil {
			return
		}
		var req struct {
			BaseTree string           `json:"base_tree"`
			Tree     []map[string]any `json:"tree"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		g.treeReqs = append(g.treeReqs, req.Tree)
		base, ok := g.trees[req.BaseTree]
		if !ok {
			fail(w, http.StatusUnprocessableEntity, "Invalid tree info")
			return
		}
		files := map[string]fakeEntry{}
		for p, e := range base {
			files[p] = e
		}
		for _, e := range req.Tree {
			path, _ := e["path"].(string)
			mode, _ := e["mode"].(string)
			sha, present := e["sha"]
			content, inline := e["content"]
			switch {
			case present == inline || e["type"] != "blob" || (mode != "100644" && mode != "100755" && mode != "120000"):
				fail(w, http.StatusUnprocessableEntity, "Invalid tree info")
				return
			case inline:
				text, ok := content.(string)
				if !ok {
					fail(w, http.StatusUnprocessableEntity, "Invalid tree info: content isn't a string")
					return
				}
				sha := blobSHA([]byte(text))
				g.blobs[sha] = []byte(text)
				files[path] = fakeEntry{mode, sha}
			case sha == nil:
				if _, ok := files[path]; !ok {
					fail(w, http.StatusUnprocessableEntity, "GitRPC::BadObjectState")
					return
				}
				delete(files, path)
			default:
				s, _ := sha.(string)
				if _, ok := g.blobs[s]; !ok {
					fail(w, http.StatusUnprocessableEntity, "Invalid tree info: "+s+" isn't a blob")
					return
				}
				files[path] = fakeEntry{mode, s}
			}
		}
		reply(w, http.StatusCreated, map[string]string{"sha": g.putTree(files)})
	})
	handle("POST /repositories/{id}/git/commits", "POST commits", func(w http.ResponseWriter, r *http.Request) {
		g := writable(w, r)
		if g == nil {
			return
		}
		var req struct {
			Message string
			Tree    string
			Parents []string
		}
		json.NewDecoder(r.Body).Decode(&req)
		if _, ok := g.trees[req.Tree]; !ok {
			fail(w, http.StatusUnprocessableEntity, "Tree SHA does not exist")
			return
		}
		for _, p := range req.Parents {
			if _, ok := g.commits[p]; !ok {
				fail(w, http.StatusUnprocessableEntity, "Parent SHA does not exist or is not a commit object")
				return
			}
		}
		// Real commits carry a timestamp, so the same content makes a new SHA.
		sha := gitSHA("commit", req.Tree, strings.Join(req.Parents, ","), req.Message, time.Now().String())
		g.commits[sha] = fakeCommit{tree: req.Tree, parents: req.Parents, message: req.Message}
		reply(w, http.StatusCreated, map[string]string{"sha": sha})
	})
	refuseWorkflow := func(w http.ResponseWriter, g *fakeGit, commit string) bool {
		if p := g.workflowChange(commit); p != "" && !f.workflows {
			fail(w, http.StatusForbidden, "refusing to allow a GitHub App to create or update workflow `"+p+"` without `workflows` permission")
			return true
		}
		return false
	}
	handle("POST /repositories/{id}/git/refs", "POST refs", func(w http.ResponseWriter, r *http.Request) {
		g := writable(w, r)
		if g == nil {
			return
		}
		var req struct{ Ref, SHA string }
		json.NewDecoder(r.Body).Decode(&req)
		ref, ok := strings.CutPrefix(req.Ref, "refs/")
		switch {
		case !ok || !strings.Contains(ref, "/"):
			fail(w, http.StatusUnprocessableEntity, "Reference name must start with 'refs/' and have at least two slashes")
		case g.refs[ref] != "":
			fail(w, http.StatusUnprocessableEntity, "Reference already exists")
		case g.commits[req.SHA].tree == "":
			fail(w, http.StatusUnprocessableEntity, "Object does not exist")
		case refuseWorkflow(w, g, req.SHA):
		default:
			g.refs[ref] = req.SHA
			reply(w, http.StatusCreated, map[string]any{"ref": req.Ref, "object": map[string]string{"sha": req.SHA}})
		}
	})
	handle("GET /repositories/{id}/git/ref/{ref...}", "GET ref", func(w http.ResponseWriter, r *http.Request) {
		g := writable(w, r)
		if g == nil {
			return
		}
		sha, ok := g.refs[r.PathValue("ref")]
		if !ok {
			fail(w, http.StatusNotFound, "Not Found")
			return
		}
		reply(w, http.StatusOK, map[string]any{"ref": "refs/" + r.PathValue("ref"), "object": map[string]string{"sha": sha, "type": "commit"}})
	})
	handle("PATCH /repositories/{id}/git/refs/{ref...}", "PATCH ref", func(w http.ResponseWriter, r *http.Request) {
		g := writable(w, r)
		if g == nil {
			return
		}
		var req struct {
			SHA   string
			Force bool
		}
		json.NewDecoder(r.Body).Decode(&req)
		old, ok := g.refs[r.PathValue("ref")]
		switch {
		case !ok:
			fail(w, http.StatusUnprocessableEntity, "Reference does not exist")
		case !req.Force && !slices.Contains(g.commits[req.SHA].parents, old):
			fail(w, http.StatusUnprocessableEntity, "Update is not a fast forward")
		case refuseWorkflow(w, g, req.SHA):
		default:
			g.refs[r.PathValue("ref")] = req.SHA
			reply(w, http.StatusOK, map[string]any{"ref": "refs/" + r.PathValue("ref"), "object": map[string]string{"sha": req.SHA}})
		}
	})

	// Pull requests.
	handle("POST /repositories/{id}/pulls", "POST pulls", func(w http.ResponseWriter, r *http.Request) {
		g := writable(w, r)
		if g == nil {
			return
		}
		var req github.NewPullRequest
		json.NewDecoder(r.Body).Decode(&req)
		if g.refs["heads/"+req.Head] == "" || g.refs["heads/"+req.Base] == "" {
			fail(w, http.StatusUnprocessableEntity, "Validation Failed")
			return
		}
		owner := strings.Split(g.repo.FullName, "/")[0]
		for _, p := range g.pulls {
			if p.Head == req.Head && p.State == "open" {
				w.WriteHeader(http.StatusUnprocessableEntity)
				json.NewEncoder(w).Encode(map[string]any{"message": "Validation Failed", "errors": []map[string]string{
					{"resource": "PullRequest", "code": "custom", "message": "A pull request already exists for " + owner + ":" + req.Head + "."}}})
				return
			}
		}
		p := &fakePull{Number: 41 + len(g.pulls), Title: req.Title, Body: req.Body, Head: req.Head, Base: req.Base, State: "open"}
		g.pulls = append(g.pulls, p)
		reply(w, http.StatusCreated, github.PullRequest{Number: p.Number, HTMLURL: fmt.Sprintf("https://github.com/%s/pull/%d", g.repo.FullName, p.Number), State: "open"})
	})
	pull := func(w http.ResponseWriter, g *fakeGit, number string) *fakePull {
		for _, p := range g.pulls {
			if strconv.Itoa(p.Number) == number {
				return p
			}
		}
		fail(w, http.StatusNotFound, "Not Found")
		return nil
	}
	handle("GET /repositories/{id}/pulls/{number}", "GET pull", func(w http.ResponseWriter, r *http.Request) {
		g := writable(w, r)
		if g == nil {
			return
		}
		p := pull(w, g, r.PathValue("number"))
		if p == nil {
			return
		}
		out := github.PullRequest{Number: p.Number, HTMLURL: fmt.Sprintf("https://github.com/%s/pull/%d", g.repo.FullName, p.Number), State: p.State, Merged: p.Merged}
		if p.Merged {
			out.MergedBy = &github.User{ID: p.MergedBy}
		}
		reply(w, http.StatusOK, out)
	})
	handle("PATCH /repositories/{id}/pulls/{number}", "PATCH pull", func(w http.ResponseWriter, r *http.Request) {
		g := writable(w, r)
		if g == nil {
			return
		}
		p := pull(w, g, r.PathValue("number"))
		if p == nil {
			return
		}
		var req struct{ State string }
		json.NewDecoder(r.Body).Decode(&req)
		if p.Merged {
			fail(w, http.StatusUnprocessableEntity, "Validation Failed")
			return
		}
		if req.State == "open" || req.State == "closed" {
			p.State = req.State
		}
		reply(w, http.StatusOK, github.PullRequest{Number: p.Number, State: p.State})
	})
	handle("POST /repositories/{id}/issues/{number}/comments", "POST comment", func(w http.ResponseWriter, r *http.Request) {
		g := writable(w, r)
		if g == nil {
			return
		}
		p := pull(w, g, r.PathValue("number"))
		if p == nil {
			return
		}
		var req struct{ Body string }
		json.NewDecoder(r.Body).Decode(&req)
		p.Comments = append(p.Comments, req.Body)
		reply(w, http.StatusCreated, map[string]any{"id": len(p.Comments), "body": req.Body})
	})
	handle("GET /repositories/{id}/pulls", "GET pulls", func(w http.ResponseWriter, r *http.Request) {
		g := writable(w, r)
		if g == nil {
			return
		}
		out := []github.PullRequest{}
		for _, p := range g.pulls {
			owner := strings.Split(g.repo.FullName, "/")[0]
			if owner+":"+p.Head == r.URL.Query().Get("head") && p.State == r.URL.Query().Get("state") {
				out = append(out, github.PullRequest{Number: p.Number, HTMLURL: fmt.Sprintf("https://github.com/%s/pull/%d", g.repo.FullName, p.Number), State: p.State})
			}
		}
		reply(w, http.StatusOK, out)
	})
	return f
}
