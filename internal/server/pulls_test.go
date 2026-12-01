package server_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/client"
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

func newPREnv(t *testing.T) *prEnv {
	t.Helper()
	e := &prEnv{authEnv: newAuthEnv(t)}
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

// webhook delivers a signed pull_request event about weekend-org/recipe-app.
func (e *prEnv) prWebhook(action string, number int, merged bool) {
	e.t.Helper()
	body, _ := json.Marshal(map[string]any{
		"action": action, "number": number,
		"pull_request": map[string]any{"number": number, "merged": merged, "state": "closed"},
		"repository":   map[string]any{"id": e.gh.repoID(recipeRepo), "full_name": recipeRepo},
		"installation": map[string]any{"id": 200},
		"sender":       map[string]any{"id": 1, "login": "Aisha-K"},
	})
	mac := hmac.New(sha256.New, []byte("whsec"))
	mac.Write(body)
	req, _ := http.NewRequest("POST", e.url+"/webhooks/github", bytes.NewReader(body))
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	req.Header.Set("X-GitHub-Event", "pull_request")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusNoContent {
		e.t.Fatalf("webhook: %v %v", resp, err)
	}
	resp.Body.Close()
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// someChanges adds, modifies, deletes, and adds an executable.
func someChanges(base string) *api.Changes {
	return &api.Changes{
		BaseSHA: base,
		Diff:    "diff --git a/README.md b/README.md\n--- a/README.md\n+++ b/README.md\n@@ -1 +1,3 @@\n # weekend-org/recipe-app\n+\n+Now with search.\n",
		Files: []api.FileChange{
			{Path: "README.md", Mode: "100644", Content: b64("# weekend-org/recipe-app\n\nNow with search.\n")},
			{Path: "search/search.go", Mode: "100644", Content: b64("package search\n")},
			{Path: "old.txt", Deleted: true},
			{Path: "scripts/search.sh", Mode: "100755", Content: b64("#!/bin/sh\ngo run ./search\n")},
		},
	}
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

	// What GitHub received.
	e.gh.inspect(recipeRepo, func(g *fakeGit) {
		if len(g.treeReqs) != 1 {
			t.Fatalf("%d create-tree calls", len(g.treeReqs))
		}
		entries := map[string]map[string]any{}
		for _, en := range g.treeReqs[0] {
			entries[en["path"].(string)] = en
		}
		wantBlob := func(path, mode, content string) {
			t.Helper()
			en := entries[path]
			if en == nil || en["mode"] != mode || en["type"] != "blob" || en["sha"] != blobSHA([]byte(content)) {
				t.Errorf("tree entry %s = %v", path, en)
			}
		}
		wantBlob("README.md", "100644", "# weekend-org/recipe-app\n\nNow with search.\n")
		wantBlob("search/search.go", "100644", "package search\n")
		wantBlob("scripts/search.sh", "100755", "#!/bin/sh\ngo run ./search\n")
		if del, ok := entries["old.txt"]; !ok || len(entries) != 4 {
			t.Errorf("tree entries = %v", entries)
		} else if sha, present := del["sha"]; !present || sha != nil {
			t.Errorf("deleted entry = %v, want sha: null", del)
		}

		head := g.refs["heads/jove/recipe-app-1"]
		commit := g.commits[head]
		if !slices.Equal(commit.parents, []string{base}) || commit.message != "Add search\n\nAdded a search package.\n\nTask: "+taskURL+"\n" {
			t.Errorf("commit = %+v", commit)
		}
		var paths []string
		for p := range g.trees[commit.tree] {
			paths = append(paths, p)
		}
		slices.Sort(paths)
		if strings.Join(paths, " ") != "README.md scripts/build.sh scripts/search.sh search/search.go" {
			t.Errorf("committed files = %v", paths)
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

	// A pull request jove didn't open is ignored; merging jove's finishes the task.
	e.prWebhook("closed", 7, true)
	if d := e.task(1); d.Status != api.StatusReview {
		t.Fatalf("someone else's merge moved the task to %s", d.Status)
	}
	e.prWebhook("closed", 41, true)
	d = e.task(1)
	last := d.History[len(d.History)-1]
	if d.Status != api.StatusDone || d.PR.State != api.PRMerged || last.Kind != "task.pr_merged" || last.Actor != "aisha-k" {
		t.Fatalf("after merge: %s, PR %+v, last event %+v", d.Status, d.PR, last)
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

	e.prWebhook("closed", 41, false)
	d := e.task(1)
	if d.Status != api.StatusFailed || d.PR.State != api.PRClosed || d.PR.Error != "the pull request was closed without merging" {
		t.Fatalf("after close: %s, PR %+v", d.Status, d.PR)
	}
	e.prWebhook("reopened", 41, false)
	if d := e.task(1); d.Status != api.StatusReview || d.PR.State != api.PROpen {
		t.Fatalf("after reopen: %s, PR %+v", d.Status, d.PR)
	}
	e.prWebhook("closed", 41, false)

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
		"bad mode":   {BaseSHA: base, Files: []api.FileChange{file("link", "120000")}},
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
	// GitHub's own closed event for it doesn't fail the requeued task.
	e.prWebhook("closed", 41, false)
	if d := e.task(1); d.Status != api.StatusQueued {
		t.Fatalf("the superseded PR's closed event moved the task to %s", d.Status)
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
