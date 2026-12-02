package server_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/client"
	"jove.run/jove/internal/server"
)

const recipeRepo = "weekend-org/recipe-app"

// prEnv is aisha-k, signed in, owning the group weekend: linked to GitHub
// installation 200, with weekend/recipe-app connected to
// weekend-org/recipe-app, and her runner aisha-k/macbook serving it.
type prEnv struct {
	*authEnv
	aisha  *http.Client
	runner *client.Client
}

func newPREnv(t *testing.T, opts ...func(*server.Config)) *prEnv {
	t.Helper()
	e := &prEnv{authEnv: newAuthEnv(t, opts...)}
	e.setUp()
	e.aisha = e.signIn(1, "/")
	e.expect("POST", "/v1/groups", api.CreateGroupRequest{Handle: "weekend"}, http.StatusCreated)
	e.expect("PUT", "/v1/groups/weekend/github", api.LinkGitHubRequest{InstallationID: 200}, http.StatusOK)
	e.expect("POST", "/v1/projects", api.CreateProjectRequest{
		Owner: "weekend", Name: "recipe-app", Repo: &api.ProjectRepoRequest{Connect: recipeRepo},
	}, http.StatusCreated)
	e.runner = e.newRunner("macbook", "weekend/recipe-app")
	return e
}

// expect sends a request as aisha-k and checks its status.
func (e *prEnv) expect(method, path string, body any, want int) string {
	e.t.Helper()
	resp, out := e.do(e.aisha, method, path, body)
	if resp.StatusCode != want {
		e.t.Fatalf("%s %s: %d %s, want %d", method, path, resp.StatusCode, out, want)
	}
	return out
}

func (e *prEnv) newRunner(name string, projects ...string) *client.Client {
	e.t.Helper()
	reg := decodeAs[api.RegisterRunnerResponse](e.t, e.expect("POST", "/v1/runners",
		api.RegisterRunnerRequest{Name: name, Agent: "fake", Projects: projects}, http.StatusCreated))
	return client.New(e.url).WithToken(reg.Token)
}

func (e *prEnv) addTask(title string) api.Task {
	e.t.Helper()
	return decodeAs[api.Task](e.t, e.expect("POST", "/v1/projects/weekend/recipe-app/tasks", api.CreateTaskRequest{Title: title}, http.StatusCreated))
}

func (e *prEnv) task(number int64) api.TaskDetail {
	e.t.Helper()
	return decodeAs[api.TaskDetail](e.t, e.expect("GET", "/v1/projects/weekend/recipe-app/tasks/"+itoa(number), nil, http.StatusOK))
}

// claim has the runner pick up the next task, which must be there.
func (e *prEnv) claim() api.Claim {
	e.t.Helper()
	c, ok, err := e.runner.NextTask(context.Background(), 0)
	if err != nil || !ok {
		e.t.Fatalf("claim: %v, %v", ok, err)
	}
	return c
}

// waitFor polls a task until cond holds.
func (e *prEnv) waitFor(number int64, what string, cond func(api.TaskDetail) bool) api.TaskDetail {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		d := e.task(number)
		if cond(d) {
			return d
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("waiting for %s: task is %s, PR %+v", what, d.Status, d.PR)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func prState(state string) func(api.TaskDetail) bool {
	return func(d api.TaskDetail) bool { return d.PR != nil && d.PR.State == state }
}

// expectWatched checks the server follows exactly pull request #41, last
// seen in state, or none at all with no state.
func (e *prEnv) expectWatched(state ...string) {
	e.t.Helper()
	prs, err := e.store.WatchedPRs(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	switch {
	case len(state) == 0 && len(prs) == 0:
	case len(state) == 1 && len(prs) == 1 && prs[0].Number == 41 && prs[0].State == state[0] &&
		prs[0].Repo == recipeRepo && prs[0].InstallationID == 200:
	default:
		e.t.Fatalf("watched pull requests = %+v, want #41 %v", prs, state)
	}
}

// onGitHub changes pull request number in weekend-org/recipe-app on GitHub
// (merged ones by aisha-k, GitHub id 1), then has the server look, as its
// background loop does every minute.
func (e *prEnv) onGitHub(number int, state string, merged bool) {
	e.t.Helper()
	by := int64(0)
	if merged {
		by = 1
	}
	e.gh.setPull(recipeRepo, number, state, merged, by)
	server.PollPRs(e.srv.Load(), context.Background())
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// logo is a small binary file: bytes that aren't UTF-8, and NULs.
var logo = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0x0d, 0xff, 0xfe}

// someChanges adds, modifies, deletes, and adds an executable, a binary
// file and a symbolic link.
func someChanges(base string) *api.Changes {
	return &api.Changes{
		BaseSHA: base,
		Diff:    "diff --git a/README.md b/README.md\n--- a/README.md\n+++ b/README.md\n@@ -1 +1,3 @@\n # weekend-org/recipe-app\n+\n+Now with search.\n",
		Files: []api.FileChange{
			{Path: "README.md", Mode: "100644", Content: b64("# weekend-org/recipe-app\n\nNow with search.\n")},
			{Path: "assets/logo.png", Mode: "100644", Content: base64.StdEncoding.EncodeToString(logo)},
			{Path: "docs/search.go", Mode: "120000", Content: b64("../search/search.go")},
			{Path: "old.txt", Deleted: true},
			{Path: "scripts/search.sh", Mode: "100755", Content: b64("#!/bin/sh\ngo run ./search\n")},
			{Path: "search/search.go", Mode: "100644", Content: b64("package search\n")},
		},
	}
}

// committed is the files on a branch, holding the fake's lock.
func committed(g *fakeGit, branch string) map[string]fakeEntry {
	return g.trees[g.commits[g.refs["heads/"+branch]].tree]
}

func TestTaskToPullRequest(t *testing.T) {
	ctx := context.Background()
	e := newPREnv(t)
	e.run(10 * time.Millisecond)
	e.addTask("Add search")

	// The claim carries read-only access to the repository, and nothing more.
	claim := e.claim()
	repoID := e.gh.repoID(recipeRepo)
	r := claim.Repo
	if r == nil || r.FullName != recipeRepo || r.CloneURL != e.cfg.GitHub.WebBase+"/weekend-org/recipe-app.git" || r.DefaultBranch != "main" ||
		r.Token != "ghs_200_ro_"+itoa(repoID) || time.Until(r.ExpiresAt) < 50*time.Minute {
		t.Fatalf("claim.Repo = %+v", r)
	}
	if scoped := e.gh.scopedRequests(); len(scoped) != 1 || !slices.Equal(scoped[0].RepositoryIDs, []int64{repoID}) {
		t.Fatalf("scoped token requests = %+v", scoped)
	}

	// The runner sends back its changes; jove takes it from there.
	base := e.gh.baseSHA(recipeRepo)
	changes := someChanges(base)
	done, err := e.runner.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{Summary: "Added a search package.", Changes: changes})
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != api.StatusReview || done.PR == nil || done.PR.State != api.PROpening {
		t.Fatalf("completed: %s, PR %+v", done.Status, done.PR)
	}

	d := e.waitFor(1, "the pull request to open", prState(api.PROpen))
	pr := api.PullRequest{Number: 41, URL: "https://github.com/weekend-org/recipe-app/pull/41", Branch: "jove/recipe-app-1", State: api.PROpen}
	if *d.PR != pr || d.Status != api.StatusReview {
		t.Fatalf("task: %s, PR %+v", d.Status, d.PR)
	}
	if len(d.AttemptLog) != 1 || d.AttemptLog[0].Diff != changes.Diff || d.AttemptLog[0].DiffTruncated || d.AttemptLog[0].PRURL != pr.URL {
		t.Fatalf("attempt log = %+v", d.AttemptLog)
	}
	list := decodeAs[[]api.Task](t, e.expect("GET", "/v1/projects/weekend/recipe-app/tasks", nil, http.StatusOK))
	if len(list) != 1 || list[0].PR == nil || *list[0].PR != pr {
		t.Fatalf("task list = %+v", list)
	}
	taskURL := e.url + "/weekend/recipe-app?task=1"

	// What GitHub received: text inline in one create-tree request, and a
	// blob only for the binary file.
	if n := e.gh.count("POST blobs"); n != 1 {
		t.Errorf("%d blobs created, want 1 (for the binary file)", n)
	}
	e.gh.inspect(recipeRepo, func(g *fakeGit) {
		if len(g.treeReqs) != 1 {
			t.Fatalf("%d create-tree calls", len(g.treeReqs))
		}
		entries := map[string]map[string]any{}
		for _, en := range g.treeReqs[0] {
			entries[en["path"].(string)] = en
		}
		wantInline := func(path, mode, content string) {
			t.Helper()
			en := entries[path]
			if _, sha := en["sha"]; en == nil || en["mode"] != mode || en["type"] != "blob" || en["content"] != content || sha {
				t.Errorf("tree entry %s = %v, want its content inline", path, en)
			}
		}
		wantInline("README.md", "100644", "# weekend-org/recipe-app\n\nNow with search.\n")
		wantInline("search/search.go", "100644", "package search\n")
		wantInline("scripts/search.sh", "100755", "#!/bin/sh\ngo run ./search\n")
		wantInline("docs/search.go", "120000", "../search/search.go") // a symbolic link: its target
		if en := entries["assets/logo.png"]; en == nil || en["mode"] != "100644" || en["sha"] != blobSHA(logo) || en["content"] != nil {
			t.Errorf("binary tree entry = %v, want its blob", en)
		}
		if del, ok := entries["old.txt"]; !ok || len(entries) != 6 {
			t.Errorf("tree entries = %v", entries)
		} else if sha, present := del["sha"]; !present || sha != nil || del["content"] != nil {
			t.Errorf("deleted entry = %v, want sha: null", del)
		}
		if g.treeReqs[0][0]["path"] != "old.txt" {
			t.Errorf("deletions should come first: %v", g.treeReqs[0])
		}

		head := g.refs["heads/jove/recipe-app-1"]
		commit := g.commits[head]
		if !slices.Equal(commit.parents, []string{base}) || commit.message != "Add search\n\nAdded a search package.\n\nTask: "+taskURL+"\n" {
			t.Errorf("commit = %+v", commit)
		}
		files := committed(g, "jove/recipe-app-1")
		var paths []string
		for p := range files {
			paths = append(paths, p)
		}
		slices.Sort(paths)
		if strings.Join(paths, " ") != "README.md assets/logo.png docs/search.go scripts/build.sh scripts/search.sh search/search.go" {
			t.Errorf("committed files = %v", paths)
		}
		for _, f := range changes.Files {
			raw, _ := base64.StdEncoding.DecodeString(f.Content)
			if got := files[f.Path]; !f.Deleted && got != (fakeEntry{f.Mode, blobSHA(raw)}) {
				t.Errorf("committed %s = %+v, want mode %s, blob %s", f.Path, got, f.Mode, blobSHA(raw))
			}
		}
		if g.refs["heads/main"] != base {
			t.Errorf("main moved: jove must only write its own branch")
		}

		if len(g.pulls) != 1 {
			t.Fatalf("%d pull requests", len(g.pulls))
		}
		p := g.pulls[0]
		if p.Title != "Add search" || p.Head != "jove/recipe-app-1" || p.Base != "main" ||
			!strings.HasPrefix(p.Body, "Added a search package.\n") ||
			!strings.Contains(p.Body, "aisha-k's runner `macbook` with fake, attempt 1") ||
			!strings.Contains(p.Body, "[weekend/recipe-app#1]("+taskURL+")") {
			t.Errorf("pull request = %+v", p)
		}
	})

	// While it's open, asking GitHub changes nothing; merging it finishes
	// the task, and asking again after that changes nothing either.
	server.PollPRs(e.srv.Load(), context.Background())
	if d := e.task(1); d.Status != api.StatusReview {
		t.Fatalf("an open pull request moved the task to %s", d.Status)
	}
	e.onGitHub(41, "closed", true)
	server.PollPRs(e.srv.Load(), context.Background())
	e.expectWatched() // merged: nothing more can happen to it
	d = e.task(1)
	last := d.History[len(d.History)-1]
	if d.Status != api.StatusDone || d.PR.State != api.PRMerged || last.Kind != "task.pr_merged" || last.Actor != "aisha-k" {
		t.Fatalf("after merge: %s, PR %+v, last event %+v", d.Status, d.PR, last)
	}
}

// publishFiles completes the next task's attempt with want (path → content)
// added and old.txt deleted, waits for task number's pull request to open,
// and checks every file was committed as sent and each create-tree request
// kept to inlineTree. It returns how many requests each GitHub endpoint had
// meanwhile.
func (e *prEnv) publishFiles(number int64, want map[string][]byte, inlineTree int) map[string]int {
	e.t.Helper()
	claim := e.claim()
	changes := &api.Changes{BaseSHA: e.gh.baseSHA(recipeRepo), Files: []api.FileChange{{Path: "old.txt", Deleted: true}}}
	for path, content := range want {
		changes.Files = append(changes.Files, api.FileChange{Path: path, Mode: "100644", Content: base64.StdEncoding.EncodeToString(content)})
	}
	before := e.gh.callCounts()
	if _, err := e.runner.CompleteAttempt(context.Background(), claim.AttemptID, api.CompleteRequest{Changes: changes}); err != nil {
		e.t.Fatal(err)
	}
	d := e.waitFor(number, "the pull request to open", prState(api.PROpen))
	calls := e.gh.callCounts()
	for name, n := range before {
		calls[name] -= n
	}
	e.gh.inspect(recipeRepo, func(g *fakeGit) {
		for i, req := range g.treeReqs {
			size := 0
			for _, en := range req {
				if c, ok := en["content"].(string); ok {
					size += len(c)
				}
			}
			if size > inlineTree {
				e.t.Errorf("create-tree request %d carried %d bytes inline; the budget is %d", i, size, inlineTree)
			}
		}
		if g.treeReqs[0][0]["path"] != "old.txt" {
			e.t.Errorf("deletions should come first")
		}
		files := committed(g, d.PR.Branch)
		if _, ok := files["old.txt"]; ok || len(files) != len(want)+2 { // README.md and scripts/build.sh stay
			e.t.Errorf("committed %d files, want %d", len(files), len(want)+2)
		}
		for path, content := range want {
			if files[path] != (fakeEntry{"100644", blobSHA(content)}) {
				e.t.Errorf("committed %s = %+v, want blob %s", path, files[path], blobSHA(content))
			}
		}
	})
	return calls
}

// TestLargeChangeTakesFewRequests opens a pull request for 300 source files
// and a few more: the text goes inline in one create-tree request, and only
// binary or big files take a blob request each. One blob per file would
// have been 303 requests, well past GitHub's limit of about 80
// content-creating requests a minute.
func TestLargeChangeTakesFewRequests(t *testing.T) {
	e := newPREnv(t)
	e.run(10 * time.Millisecond)
	e.addTask("Big change")
	want := map[string][]byte{}
	for i := range 300 {
		want[fmt.Sprintf("pkg/f%03d.go", i)] = []byte(fmt.Sprintf("package pkg\n\n// F%d is file %d.\n%s", i, i, strings.Repeat("// filler\n", 100)))
	}
	want["data/huge.txt"] = []byte(strings.Repeat("y", server.MaxInlineFile) + "\n") // too big to inline
	want["assets/a.png"] = append(slices.Clone(logo), 'a')
	want["assets/b.png"] = append(slices.Clone(logo), 'b')

	calls := e.publishFiles(1, want, server.MaxInlineTree)
	if calls["POST blobs"] != 3 || calls["POST trees"] != 1 {
		t.Errorf("%d blobs and %d create-tree requests; want 3 (a big text file, two binary files) and 1", calls["POST blobs"], calls["POST trees"])
	}
	// A token, the repository, the base commit, 3 blobs, the tree, the
	// commit, the branch and the pull request.
	total := 0
	for _, n := range calls {
		total += n
	}
	if total > 10 {
		t.Errorf("opening the pull request took %d requests: %v", total, calls)
	}
}

// TestTreeRequestsChain checks a change with more text than one create-tree
// request carries: it takes a chain of them, each building on the last.
func TestTreeRequestsChain(t *testing.T) {
	e := newPREnv(t)
	server.SetInlineBudget(e.srv.Load(), 1<<10, 4<<10)
	e.run(10 * time.Millisecond)
	e.addTask("Big change")
	want := map[string][]byte{}
	for i := range 20 {
		want[fmt.Sprintf("pkg/f%02d.txt", i)] = []byte(strings.Repeat(fmt.Sprintf("%d", i%10), 999) + "\n") // 1000 bytes
	}
	want["pkg/big.txt"] = []byte(strings.Repeat("z", 2<<10)) // over the file budget: a blob

	calls := e.publishFiles(1, want, 4<<10)
	if calls["POST blobs"] != 1 || calls["POST trees"] != 5 {
		t.Errorf("%d blobs and %d create-tree requests; want 1 and 5 (4 KB of files each)", calls["POST blobs"], calls["POST trees"])
	}
}

func TestClosedPullRequestFailsTheTask(t *testing.T) {
	ctx := context.Background()
	e := newPREnv(t)
	e.run(10 * time.Millisecond)
	e.addTask("Add search")
	claim := e.claim()
	if _, err := e.runner.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{Changes: someChanges(e.gh.baseSHA(recipeRepo))}); err != nil {
		t.Fatal(err)
	}
	e.waitFor(1, "the pull request to open", prState(api.PROpen))
	e.expectWatched(api.PROpen)

	e.onGitHub(41, "closed", false)
	// Still followed while the task is failed, in case it's reopened.
	e.expectWatched(api.PRClosed)
	d := e.task(1)
	if d.Status != api.StatusFailed || d.PR.State != api.PRClosed || d.PR.Error != "the pull request was closed without merging" {
		t.Fatalf("after close: %s, PR %+v", d.Status, d.PR)
	}
	e.onGitHub(41, "open", false)
	if d := e.task(1); d.Status != api.StatusReview || d.PR.State != api.PROpen {
		t.Fatalf("after reopen: %s, PR %+v", d.Status, d.PR)
	}
	e.onGitHub(41, "closed", false)

	// A retry keeps the old pull request until the next attempt opens its own,
	// on a branch of its own.
	e.expect("POST", "/v1/projects/weekend/recipe-app/tasks/1/retry", nil, http.StatusOK)
	claim = e.claim()
	if claim.Attempt != 2 || claim.Task.PR == nil || claim.Task.PR.Number != 41 {
		t.Fatalf("retry claim: attempt %d, PR %+v", claim.Attempt, claim.Task.PR)
	}
	if _, err := e.runner.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{Changes: someChanges(e.gh.baseSHA(recipeRepo))}); err != nil {
		t.Fatal(err)
	}
	d = e.waitFor(1, "the second pull request", func(d api.TaskDetail) bool { return d.PR.Number == 42 && d.PR.State == api.PROpen })
	if d.PR.Branch != "jove/recipe-app-1-2" || d.AttemptLog[0].PRURL != "https://github.com/weekend-org/recipe-app/pull/41" {
		t.Fatalf("second PR %+v, attempts %+v", d.PR, d.AttemptLog)
	}
}

func TestCompleteRejectsBadChanges(t *testing.T) {
	ctx := context.Background()
	e := newPREnv(t)
	e.addTask("Add search")
	claim := e.claim()
	base := e.gh.baseSHA(recipeRepo)
	file := func(path, mode string) api.FileChange {
		return api.FileChange{Path: path, Mode: mode, Content: b64("x")}
	}
	for name, ch := range map[string]*api.Changes{
		"bad path":   {BaseSHA: base, Files: []api.FileChange{file("../../etc/passwd", "100644")}},
		".git":       {BaseSHA: base, Files: []api.FileChange{file(".git/hooks/post-checkout", "100755")}},
		"too many":   {BaseSHA: base, Files: make([]api.FileChange, api.MaxChangedFiles+1)},
		"bad mode":   {BaseSHA: base, Files: []api.FileChange{file("vendor/lib", "160000")}},
		"bad link":   {BaseSHA: base, Files: []api.FileChange{{Path: "docs/passwd", Mode: "120000", Content: b64("../../etc/passwd")}}},
		"short base": {BaseSHA: base[:12], Files: []api.FileChange{file("a", "100644")}},
	} {
		_, err := e.runner.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{Changes: ch})
		var ce *client.Error
		if !errors.As(err, &ce) || ce.Status != http.StatusBadRequest || ce.Code != api.CodeInvalid {
			t.Errorf("%s: %v", name, err)
		}
	}
	// None of that touched the attempt; good changes still go through, and a
	// completion may be far bigger than other requests.
	big := someChanges(base)
	big.Files = append(big.Files, api.FileChange{Path: "data/big.bin", Mode: "100644", Content: base64.StdEncoding.EncodeToString(make([]byte, 3<<20))})
	if task, err := e.runner.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{Changes: big}); err != nil || task.Status != api.StatusReview {
		t.Fatalf("good changes: %+v, %v", task, err)
	}

	// Changes on a project with no repository have nowhere to go.
	e.expect("POST", "/v1/projects", api.CreateProjectRequest{Owner: "weekend", Name: "plain"}, http.StatusCreated)
	plain := e.newRunner("laptop", "weekend/plain")
	e.expect("POST", "/v1/projects/weekend/plain/tasks", api.CreateTaskRequest{Title: "no repo"}, http.StatusCreated)
	c, ok, err := plain.NextTask(ctx, 0)
	if err != nil || !ok || c.Repo != nil {
		t.Fatalf("claim without a repo: %+v, %v, %v", c.Repo, ok, err)
	}
	_, err = plain.CompleteAttempt(ctx, c.AttemptID, api.CompleteRequest{Changes: someChanges(base)})
	wantStatus(t, err, http.StatusBadRequest, api.CodeInvalid)
	// The fake agent (or an older runner) sends no changes: done, as before.
	if task, err := plain.CompleteAttempt(ctx, c.AttemptID, api.CompleteRequest{Summary: "ok"}); err != nil || task.Status != api.StatusDone || task.PR != nil {
		t.Fatalf("legacy completion: %+v, %v", task, err)
	}
}

func TestMintFailureRequeuesTheTask(t *testing.T) {
	ctx := context.Background()
	e := newPREnv(t)
	e.addTask("Add search")

	// GitHub has a bad moment: the runner gets a retryable error and the task
	// goes back to the queue as if nobody had claimed it.
	e.gh.failNext("POST scoped token", http.StatusBadGateway, 1)
	_, _, err := e.runner.NextTask(ctx, 0)
	wantStatus(t, err, http.StatusServiceUnavailable, "github")
	d := e.task(1)
	if d.Status != api.StatusQueued || d.Attempts != 0 || len(d.AttemptLog) != 0 || len(d.History) != 1 {
		t.Fatalf("after a failed mint: %s, %d attempts, history %+v", d.Status, d.Attempts, d.History)
	}
	if c := e.claim(); c.Attempt != 1 || c.Repo == nil {
		t.Fatalf("claim after the failure: attempt %d, repo %+v", c.Attempt, c.Repo)
	}
}

func TestLostRepoAccessFailsTheClaim(t *testing.T) {
	ctx := context.Background()
	e := newPREnv(t)
	e.addTask("Add search")
	// GitHub says the installation can't reach the repository any more: that
	// won't fix itself, so the task fails, and the runner hears there's nothing
	// to do rather than an error.
	e.gh.failNext("POST scoped token", http.StatusUnprocessableEntity, 1)
	if _, ok, err := e.runner.NextTask(ctx, 0); ok || err != nil {
		t.Fatalf("claim: %v, %v", ok, err)
	}
	d := e.task(1)
	if d.Status != api.StatusFailed || len(d.AttemptLog) != 1 || !strings.Contains(d.AttemptLog[0].Error, "can't reach weekend-org/recipe-app") {
		t.Fatalf("after losing access: %s, %+v", d.Status, d.AttemptLog)
	}
}

func TestPublishFailure(t *testing.T) {
	ctx := context.Background()
	e := newPREnv(t)
	e.run(time.Millisecond)

	// A few temporary failures are retried.
	e.addTask("Add search")
	e.gh.failNext("POST blobs", http.StatusBadGateway, 2)
	claim := e.claim()
	e.runner.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{Changes: someChanges(e.gh.baseSHA(recipeRepo))})
	e.waitFor(1, "the pull request to open after retries", prState(api.PROpen))

	// A repository jove can't reach any more isn't: the pull request fails,
	// saying why, and so does the task, so it can be retried.
	e.addTask("Add filters")
	claim = e.claim()
	e.gh.failNext("GET repo", http.StatusNotFound, -1)
	before := e.gh.count("GET repo")
	e.runner.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{Changes: someChanges(e.gh.baseSHA(recipeRepo))})
	d := e.waitFor(2, "the pull request to fail", prState(api.PRFailed))
	if d.Status != api.StatusFailed || !strings.Contains(d.PR.Error, "lost access to weekend-org/recipe-app") || d.PR.Number != 0 {
		t.Fatalf("failed publish: %s, PR %+v", d.Status, d.PR)
	}
	if n := e.gh.count("GET repo") - before; n != 1 {
		t.Fatalf("a 404 was tried %d times; it won't fix itself", n)
	}
}

func TestRateLimitsAreWaitedOut(t *testing.T) {
	ctx := context.Background()
	e := newPREnv(t)
	// An hour between tries at failures: if a rate limit counted as one, the
	// pull request couldn't open in time.
	e.run(time.Hour)

	// GitHub's secondary rate limit says to come back in a second, twice:
	// jove waits as told, then carries on where it was.
	e.addTask("Add search")
	claim := e.claim()
	e.gh.rateLimitNext("POST trees", 2, "1")
	e.runner.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{Changes: someChanges(e.gh.baseSHA(recipeRepo))})
	e.waitFor(1, "the pull request to open after waiting out the rate limit", prState(api.PROpen))
	times := e.gh.callTimes("POST trees")
	if len(times) != 3 || e.gh.count("POST blobs") != 1 {
		t.Fatalf("%d create-tree requests, %d blobs; want 3 and 1", len(times), e.gh.count("POST blobs"))
	}
	for i := 1; i < len(times); i++ {
		if gap := times[i].Sub(times[i-1]); gap < time.Second {
			t.Errorf("asked again after %v; GitHub said to wait a second", gap)
		}
	}

	// Asked to wait longer than jove does, it gives up at once, without
	// asking again, and says why.
	e.addTask("Add filters")
	claim = e.claim()
	e.gh.rateLimitNext("POST commits", 1, "3600")
	before := e.gh.count("POST commits")
	e.runner.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{Changes: someChanges(e.gh.baseSHA(recipeRepo))})
	d := e.waitFor(2, "the pull request to fail", prState(api.PRFailed))
	if !strings.Contains(d.PR.Error, "GitHub kept rate limiting jove") || !strings.Contains(d.PR.Error, "make the commit") || d.Status != api.StatusFailed {
		t.Fatalf("rate limited: %s, PR %+v", d.Status, d.PR)
	}
	if n := e.gh.count("POST commits") - before; n != 1 {
		t.Fatalf("made the commit %d times; GitHub said to wait an hour", n)
	}
}

func TestWorkflowChangesFail(t *testing.T) {
	ctx := context.Background()
	e := newPREnv(t)
	e.run(time.Millisecond)
	withCI := func() *api.Changes {
		ch := someChanges(e.gh.baseSHA(recipeRepo))
		ch.Files = append(ch.Files, api.FileChange{Path: ".github/workflows/ci.yml", Mode: "100644", Content: b64("on: push\n")})
		return ch
	}
	wantExplained := func(d api.TaskDetail) {
		t.Helper()
		for _, want := range []string{
			"The jove app can't change GitHub Actions workflows",
			"the change to .github/workflows/ci.yml needs to be made by a person",
			"grant it the Workflows permission",
		} {
			if !strings.Contains(d.PR.Error, want) {
				t.Errorf("PR error %q doesn't say %q", d.PR.Error, want)
			}
		}
		if d.Status != api.StatusFailed {
			t.Errorf("task is %s, want failed so it can be retried", d.Status)
		}
	}

	// The installation's token says the app hasn't the Workflows permission:
	// jove says so before writing anything.
	e.addTask("Add CI")
	claim := e.claim()
	before := e.gh.callCounts()
	e.runner.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{Changes: withCI()})
	wantExplained(e.waitFor(1, "the pull request to fail", prState(api.PRFailed)))
	for name, n := range e.gh.callCounts() {
		if n != before[name] && name != "POST access_tokens" {
			t.Errorf("%d requests to %s before refusing; want none", n-before[name], name)
		}
	}

	// If the token doesn't list its permissions, jove finds out from GitHub's
	// refusal, and says the same, without trying again.
	e.gh.hidePermissions()
	e.addTask("Add CI again")
	claim = e.claim()
	e.runner.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{Changes: withCI()})
	wantExplained(e.waitFor(2, "the pull request to fail", prState(api.PRFailed)))
	if n := e.gh.count("POST refs"); n != 1 {
		t.Errorf("tried to create the branch %d times; GitHub's refusal won't change", n)
	}

	// Once the owner grants the permission, the next try goes through: jove
	// didn't keep the token from before.
	e.gh.grantWorkflows()
	e.addTask("Add CI, with permission")
	claim = e.claim()
	e.runner.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{Changes: withCI()})
	d := e.waitFor(3, "the pull request to open", prState(api.PROpen))
	e.gh.inspect(recipeRepo, func(g *fakeGit) {
		if _, ok := committed(g, d.PR.Branch)[".github/workflows/ci.yml"]; !ok {
			t.Errorf("the workflow wasn't committed")
		}
	})
}

func TestPublisherResumesAfterRestart(t *testing.T) {
	ctx := context.Background()
	e := newPREnv(t)
	// The first server gets as far as pushing the branch, then GitHub fails to
	// open the pull request, and the server stops while it waits to try again.
	stop := e.run(time.Hour)
	e.gh.failNext("POST pulls", http.StatusBadGateway, -1)
	e.addTask("Add search")
	claim := e.claim()
	e.runner.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{Changes: someChanges(e.gh.baseSHA(recipeRepo))})
	deadline := time.Now().Add(10 * time.Second)
	for e.gh.count("POST pulls") == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the publisher never tried to open the pull request")
		}
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	if d := e.task(1); d.PR == nil || d.PR.State != api.PROpening {
		t.Fatalf("stopping gave up on the pull request: %+v", d.PR)
	}

	// After a restart, the new server picks it up, reusing the branch.
	e.gh.clearFail("POST pulls")
	e.restart()
	e.run(time.Millisecond)
	d := e.waitFor(1, "the pull request to open after a restart", prState(api.PROpen))
	if d.PR.Branch != "jove/recipe-app-1" {
		t.Fatalf("PR = %+v", d.PR)
	}
	e.gh.inspect(recipeRepo, func(g *fakeGit) {
		if len(g.pulls) != 1 || g.refs["heads/jove/recipe-app-1"] == "" {
			t.Fatalf("pulls %+v, refs %v", g.pulls, g.refs)
		}
	})
	if n := e.gh.count("POST refs"); n != 2 {
		t.Fatalf("branch created %d times; the restart should find the first", n)
	}
}

func TestPublishAfterRename(t *testing.T) {
	ctx := context.Background()
	e := newPREnv(t)
	e.run(10 * time.Millisecond)
	e.addTask("Add search")
	claim := e.claim()

	// The repository is renamed while the runner works. jove recorded the old
	// name at the claim, and the fake has no redirect for it: only GitHub's
	// id-based paths still reach the repository.
	e.gh.rename(recipeRepo, "weekend-org/recipes")
	if _, err := e.runner.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{Changes: someChanges(e.gh.baseSHA("weekend-org/recipes"))}); err != nil {
		t.Fatal(err)
	}
	d := e.waitFor(1, "the pull request to open", prState(api.PROpen))
	if d.PR.URL != "https://github.com/weekend-org/recipes/pull/41" {
		t.Fatalf("PR = %+v", d.PR)
	}

	// Closing it when changes are requested goes by id too.
	e.expect("POST", "/v1/projects/weekend/recipe-app/tasks/1/request-changes", api.CommentRequest{Body: "Smaller, please."}, http.StatusOK)
	e.waitFor(1, "the old pull request to close", prState(api.PRClosed))
	e.gh.inspect("weekend-org/recipes", func(g *fakeGit) {
		if len(g.pulls) != 1 || g.pulls[0].State != "closed" || len(g.pulls[0].Comments) != 1 {
			t.Fatalf("pulls = %+v", g.pulls)
		}
	})
}

func TestRequestChangesClosesTheOldPullRequest(t *testing.T) {
	ctx := context.Background()
	e := newPREnv(t)
	e.run(10 * time.Millisecond)
	e.addTask("Add search")
	claim := e.claim()
	if _, err := e.runner.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{Changes: someChanges(e.gh.baseSHA(recipeRepo))}); err != nil {
		t.Fatal(err)
	}
	e.waitFor(1, "the pull request to open", prState(api.PROpen))

	// Approving here is refused while the PR is open: merging it is what
	// finishes the task. Requesting changes sends it back to the queue, and
	// jove closes the old PR on GitHub, saying why.
	e.expect("POST", "/v1/projects/weekend/recipe-app/tasks/1/approve", nil, http.StatusConflict)
	e.expect("POST", "/v1/projects/weekend/recipe-app/tasks/1/request-changes", api.CommentRequest{Body: "Use a trie, please."}, http.StatusOK)
	d := e.waitFor(1, "the old pull request to close", prState(api.PRClosed))
	if d.Status != api.StatusQueued || !strings.Contains(d.PR.Error, "changes were requested") || d.PR.Number != 41 {
		t.Fatalf("after requesting changes: %s, PR %+v", d.Status, d.PR)
	}
	e.gh.inspect(recipeRepo, func(g *fakeGit) {
		p := g.pulls[0]
		if p.State != "closed" || len(p.Comments) != 1 || !strings.Contains(p.Comments[0], "[weekend/recipe-app#1]("+e.url+"/weekend/recipe-app?task=1)") {
			t.Fatalf("old pull request = %+v", p)
		}
	})
	if prs, err := e.store.SupersededPRs(ctx); err != nil || len(prs) != 0 {
		t.Fatalf("still superseded: %+v, %v", prs, err)
	}
	// Asking GitHub about it, now closed, doesn't fail the requeued task.
	server.PollPRs(e.srv.Load(), context.Background())
	if d := e.task(1); d.Status != api.StatusQueued {
		t.Fatalf("the superseded PR being closed moved the task to %s", d.Status)
	}

	// The next attempt gets the feedback, and its PR replaces the old one.
	claim = e.claim()
	if claim.Attempt != 2 || len(claim.Feedback) != 1 || claim.Feedback[0].Body != "Use a trie, please." {
		t.Fatalf("next claim: attempt %d, feedback %+v", claim.Attempt, claim.Feedback)
	}
	if _, err := e.runner.CompleteAttempt(ctx, claim.AttemptID, api.CompleteRequest{Changes: someChanges(e.gh.baseSHA(recipeRepo))}); err != nil {
		t.Fatal(err)
	}
	d = e.waitFor(1, "the new pull request", func(d api.TaskDetail) bool { return d.PR.Number == 42 && d.PR.State == api.PROpen })
	if d.PR.Branch != "jove/recipe-app-1-2" || d.AttemptLog[0].PRURL != "https://github.com/weekend-org/recipe-app/pull/41" ||
		d.AttemptLog[1].PRURL != d.PR.URL {
		t.Fatalf("new PR %+v, attempts %+v", d.PR, d.AttemptLog)
	}
}
