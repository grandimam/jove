package runner

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/client"
	"jove.run/jove/internal/runner/agents"
)

// fakeAPI is just enough of the jove server for one runner: it hands out
// the claims it's given, accepts heartbeats, and keeps what comes back.
type fakeAPI struct {
	mu        sync.Mutex
	claims    []api.Claim
	completed [][]byte // raw bodies, to see exactly what was sent
	failed    []api.FailRequest
	released  int
	beats     int
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	reply := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	switch path := r.URL.Path; {
	case path == "/v1/runner/next-task":
		if len(f.claims) == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		c := f.claims[0]
		f.claims = f.claims[1:]
		reply(c)
	case strings.HasSuffix(path, "/heartbeat"):
		f.beats++
		reply(api.Lease{ExpiresAt: time.Now().Add(time.Minute)})
	case strings.HasSuffix(path, "/done"):
		f.completed = append(f.completed, body)
		reply(api.Task{Status: api.StatusReview})
	case strings.HasSuffix(path, "/fail"):
		var req api.FailRequest
		json.Unmarshal(body, &req)
		f.failed = append(f.failed, req)
		reply(api.Task{Status: api.StatusFailed})
	case strings.HasSuffix(path, "/release"):
		f.released++
		reply(api.Task{Status: api.StatusQueued})
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeAPI) result(t *testing.T) api.CompleteRequest {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.completed) != 1 || len(f.failed) != 0 {
		t.Fatalf("completed %d, failed %+v", len(f.completed), f.failed)
	}
	var req api.CompleteRequest
	if err := json.Unmarshal(f.completed[0], &req); err != nil {
		t.Fatal(err)
	}
	return req
}

func (f *fakeAPI) failure(t *testing.T) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.failed) != 1 || len(f.completed) != 0 {
		t.Fatalf("failed %+v, completed %d", f.failed, len(f.completed))
	}
	return f.failed[0].Error
}

// editor is a stand-in for a real agent: it checks it was given a clone,
// then does whatever its test asks.
type editor struct {
	t    *testing.T
	do   func(dir string) error
	jobs []agents.Job
}

func (e *editor) Name() string    { return "editor" }
func (e *editor) NeedsRepo() bool { return true }

func (e *editor) Run(ctx context.Context, job agents.Job, log io.Writer) (agents.Result, error) {
	e.jobs = append(e.jobs, job)
	if _, err := os.Stat(filepath.Join(job.Dir, ".git")); err != nil {
		return agents.Result{}, errors.New("not in a clone")
	}
	io.WriteString(log, "editing\n")
	if e.do != nil {
		if err := e.do(job.Dir); err != nil {
			return agents.Result{}, err
		}
	}
	return agents.Result{Summary: "Edited a few files."}, nil
}

const proj = "weekend-hackers/recipe-app"

func claimFor(url string) api.Claim {
	return api.Claim{
		AttemptID: 7, Attempt: 1,
		Task:    api.Task{Project: proj, Number: 3, Title: "Add search by ingredient", Spec: "Search box on the recipes page."},
		LeaseMS: 300, HeartbeatEveryMS: 50,
		Repo: &api.RepoAccess{FullName: proj, CloneURL: url, DefaultBranch: "main", Token: "ghs_test", ExpiresAt: time.Now().Add(time.Hour)},
	}
}

// runOne runs a runner until it has handled one claim.
func runOne(t *testing.T, cfg Config, claims ...api.Claim) (*fakeAPI, string) {
	t.Helper()
	return runWith(t, &fakeAPI{claims: claims}, cfg)
}

// runWith is runOne with an API the test made, to watch it while it runs.
func runWith(t *testing.T, f *fakeAPI, cfg Config) (*fakeAPI, string) {
	t.Helper()
	hs := httptest.NewServer(f)
	t.Cleanup(hs.Close)
	var out bytes.Buffer
	cfg.Client = client.New(hs.URL).WithToken("jr_test")
	cfg.Out = &out
	cfg.Wait = 50 * time.Millisecond
	cfg.MaxTasks = 1
	if cfg.WorkRoot == "" {
		cfg.WorkRoot = t.TempDir()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := Run(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	return f, out.String()
}

func emptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("%s should be empty after the attempt, but has %v", dir, entries)
	}
}

func TestRunnerSendsTheAgentsChanges(t *testing.T) {
	url, sha := newRemote(t, startFiles)
	root := t.TempDir()
	agent := &editor{t: t, do: func(dir string) error { edit(t, dir); return nil }}
	f, out := runOne(t, Config{Agent: agent, WorkRoot: root}, claimFor(url))

	req := f.result(t)
	if req.Summary != "Edited a few files." || req.Changes == nil || req.Changes.BaseSHA != sha {
		t.Fatalf("result = %+v", req)
	}
	checkFiles(t, req.Changes.Files, wantEdits)
	if !strings.Contains(req.Changes.Diff, "diff --git a/README.md b/README.md") {
		t.Errorf("diff:\n%s", req.Changes.Diff)
	}

	job := agent.jobs[0]
	if job.Repo != proj || filepath.Dir(job.Dir) != root || filepath.Base(job.Dir) != "weekend-hackers-recipe-app-3-1" {
		t.Errorf("job = %+v", job)
	}
	for _, want := range []string{"clone of the GitHub repository " + proj + " (branch main)", "Task: Add search by ingredient", "Search box on the recipes page.", "Don't commit, push or create branches", "short summary"} {
		if !strings.Contains(job.Prompt, want) {
			t.Errorf("prompt is missing %q:\n%s", want, job.Prompt)
		}
	}
	for _, want := range []string{"cloning " + proj + " (main)", "cloned " + proj + " at " + sha[:12], "editor: editing", "collected changes to 6 file(s)", "✓ done " + proj + "#3"} {
		if !strings.Contains(out, want) {
			t.Errorf("output is missing %q:\n%s", want, out)
		}
	}
	emptyDir(t, root)
}

func TestRunnerKeepsTheWorkdirWhenAsked(t *testing.T) {
	url, _ := newRemote(t, startFiles)
	root := t.TempDir()
	_, out := runOne(t, Config{Agent: &editor{t: t}, WorkRoot: root, KeepWorkdir: true}, claimFor(url))
	dir := filepath.Join(root, "weekend-hackers-recipe-app-3-1")
	if _, err := os.Stat(filepath.Join(dir, "README.md")); err != nil {
		t.Fatalf("clone should still be there: %v", err)
	}
	if !strings.Contains(out, "kept the clone at "+dir) {
		t.Errorf("output:\n%s", out)
	}
}

func TestRunnerSendsAnEmptyListWhenNothingChanged(t *testing.T) {
	url, sha := newRemote(t, startFiles)
	f, out := runOne(t, Config{Agent: &editor{t: t}}, claimFor(url))
	f.result(t)
	if !bytes.Contains(f.completed[0], []byte(`"changes":{"base_sha":"`+sha+`","files":[],"diff":""}`)) {
		t.Errorf("body = %s", f.completed[0])
	}
	if !strings.Contains(out, "the agent didn't change any files") {
		t.Errorf("output:\n%s", out)
	}
}

func TestRealAgentsNeedARepository(t *testing.T) {
	agent := &editor{t: t}
	c := claimFor("")
	c.Repo = nil
	f, out := runOne(t, Config{Agent: agent}, c)
	if got := f.failure(t); got != "this project has no repository connected; an owner can connect one in the project's settings" {
		t.Errorf("error = %q", got)
	}
	if len(agent.jobs) != 0 {
		t.Error("the agent shouldn't have run")
	}
	if !strings.Contains(out, "✗ failed "+proj+"#3") {
		t.Errorf("output:\n%s", out)
	}
}

func TestFakeAgentWorksWithoutARepository(t *testing.T) {
	c := claimFor("")
	c.Repo = nil
	f, _ := runOne(t, Config{Agent: &agents.Fake{Duration: 10 * time.Millisecond}}, c)
	req := f.result(t)
	if req.Changes != nil || !strings.Contains(req.Summary, "pretended") {
		t.Errorf("result = %+v", req)
	}
}

func TestRunnerFailsOverTheLimits(t *testing.T) {
	url, _ := newRemote(t, startFiles)
	root := t.TempDir()
	agent := &editor{t: t, do: func(dir string) error { edit(t, dir); return nil }}
	// The files fit, but not with their diff and the rest of the request.
	f, _ := runOne(t, Config{Agent: agent, WorkRoot: root, limits: limits{files: 100, bytes: 1 << 20, total: 1000}}, claimFor(url))
	if got := f.failure(t); !strings.Contains(got, "with their diff, and jove can send at most 1000 bytes at once") {
		t.Errorf("error = %q", got)
	}
	emptyDir(t, root)
}

func TestRunnerCleansUpAfterAFailedAgent(t *testing.T) {
	url, _ := newRemote(t, startFiles)
	root := t.TempDir()
	agent := &editor{t: t, do: func(dir string) error {
		// Even a clone the agent made hard to delete.
		os.Chmod(filepath.Join(dir, "src"), 0o500)
		return errors.New("the agent gave up")
	}}
	f, _ := runOne(t, Config{Agent: agent, WorkRoot: root}, claimFor(url))
	if got := f.failure(t); got != "the agent gave up" {
		t.Errorf("error = %q", got)
	}
	emptyDir(t, root)
}

func TestRunnerNotesWhatItLeftOut(t *testing.T) {
	url, _ := newRemote(t, startFiles)
	agent := &editor{t: t, do: func(dir string) error { return os.Symlink("../../outside", filepath.Join(dir, "link")) }}
	f, out := runOne(t, Config{Agent: agent}, claimFor(url))
	req := f.result(t)
	if req.Summary != "Edited a few files.\n\njove left out changes it can't send yet: link (a symbolic link that points outside the repository)." || len(req.Changes.Files) != 0 {
		t.Errorf("result = %+v", req)
	}
	if !strings.Contains(out, "left out what jove can't send yet: link (a symbolic link that points outside the repository)") {
		t.Errorf("output:\n%s", out)
	}
}

func TestRunnerHeartbeatsWhileTheAgentWorks(t *testing.T) {
	url, _ := newRemote(t, startFiles)
	f := &fakeAPI{claims: []api.Claim{claimFor(url)}}
	// The agent keeps working until it has seen three heartbeats, which
	// at one every 50ms should take about 150ms.
	agent := &editor{t: t, do: func(string) error {
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			f.mu.Lock()
			beats := f.beats
			f.mu.Unlock()
			if beats >= 3 {
				return nil
			}
		}
		return errors.New("no heartbeats while the agent worked")
	}}
	runWith(t, f, Config{Agent: agent})
	f.result(t)
}

// TestCloneSendsTheTokenAsAHeader clones over HTTP from git's own server,
// which only answers with the right Authorization header.
func TestCloneSendsTheTokenAsAHeader(t *testing.T) {
	execPath := testGit(t, t.TempDir(), "--exec-path")
	backend := filepath.Join(execPath, "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skipf("no git-http-backend: %v", err)
	}
	src, _ := newRemote(t, startFiles)
	projects := filepath.Dir(strings.TrimPrefix(src, "file://"))

	const token = "ghs_s3cret"
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
	var mu sync.Mutex
	var seen []string
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization"))
		mu.Unlock()
		if r.Header.Get("Authorization") != want {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "who are you?", http.StatusUnauthorized)
			return
		}
		(&cgi.Handler{Path: backend, Env: []string{
			"GIT_PROJECT_ROOT=" + projects, "GIT_HTTP_EXPORT_ALL=1",
			"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		}}).ServeHTTP(w, r)
	}))
	defer hs.Close()
	repo := api.RepoAccess{FullName: "o/r", CloneURL: hs.URL + "/remote.git", DefaultBranch: "main", Token: token}

	ws, err := clone(context.Background(), t.TempDir(), "o-r-1-1", repo)
	if err != nil {
		t.Fatalf("clone: %v (server saw %q)", err, seen)
	}
	if _, err := os.Stat(filepath.Join(ws.dir, "README.md")); err != nil {
		t.Fatal(err)
	}
	config, _ := os.ReadFile(filepath.Join(ws.dir, ".git", "config"))
	if bytes.Contains(config, []byte(token)) || bytes.Contains(config, []byte(want[len("Basic "):])) || bytes.Contains(config, []byte("extraHeader")) {
		t.Errorf(".git/config holds the token:\n%s", config)
	}

	repo.Token = "ghs_wrong"
	_, err = clone(context.Background(), t.TempDir(), "o-r-1-2", repo)
	if err == nil || !strings.Contains(err.Error(), "couldn't clone o/r") || strings.Contains(err.Error(), "ghs_wrong") {
		t.Errorf("wrong token: %v", err)
	}
}
