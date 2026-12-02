package server_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/runner"
	"jove.run/jove/internal/runner/agents"
	"jove.run/jove/internal/server"
)

// editAgent stands in for a coding agent: it edits the clone it's given the
// way a real one would, and remembers what it was told.
type editAgent struct {
	mu     sync.Mutex
	prompt string
	dir    string
}

func (a *editAgent) Name() string    { return "edit-test" }
func (a *editAgent) NeedsRepo() bool { return true }

func (a *editAgent) Run(ctx context.Context, job agents.Job, log io.Writer) (agents.Result, error) {
	a.mu.Lock()
	a.prompt, a.dir = job.Prompt, job.Dir
	a.mu.Unlock()
	write := func(path, content string, mode os.FileMode) error {
		p := filepath.Join(job.Dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		return os.WriteFile(p, []byte(content), mode)
	}
	if err := write("search/search.go", "package search\n", 0o644); err != nil {
		return agents.Result{}, err
	}
	readme, err := os.ReadFile(filepath.Join(job.Dir, "README.md"))
	if err != nil {
		return agents.Result{}, err
	}
	if err := write("README.md", string(readme)+"\nNow with search.\n", 0o644); err != nil {
		return agents.Result{}, err
	}
	if err := os.Remove(filepath.Join(job.Dir, "old.txt")); err != nil {
		return agents.Result{}, err
	}
	// A symbolic link jove commits, and one it can't: it points outside the
	// repository.
	if err := os.MkdirAll(filepath.Join(job.Dir, "docs"), 0o755); err != nil {
		return agents.Result{}, err
	}
	if err := os.Symlink("../search/search.go", filepath.Join(job.Dir, "docs", "search.go")); err != nil {
		return agents.Result{}, err
	}
	if err := os.Symlink("../../etc/passwd", filepath.Join(job.Dir, "leak")); err != nil {
		return agents.Result{}, err
	}
	io.WriteString(log, "added search\n")
	return agents.Result{Summary: "Added a search package and mentioned it in the README."}, nil
}

// TestRunnerToMergedPullRequest runs the whole loop with the real pieces: the
// server, the runner cloning over HTTP with git, an agent editing the clone,
// jove opening the pull request, and jove noticing the merge on GitHub,
// which finishes the task.
func TestRunnerToMergedPullRequest(t *testing.T) {
	e := newPREnv(t, func(c *server.Config) { c.PRPoll = 20 * time.Millisecond })
	e.gh.hostRepo(t, recipeRepo, map[string]string{
		"README.md":        "# recipe-app\n",
		"old.txt":          "remove me\n",
		"scripts/build.sh": "+x #!/bin/sh\ngo build\n",
	})
	e.run(10 * time.Millisecond)
	e.addTask("Add search")

	agent := &editAgent{}
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	work := t.TempDir()
	done := make(chan error, 1)
	go func() {
		done <- runner.Run(ctx, runner.Config{
			Client: e.runner, Agent: agent, Out: &syncWriter{w: &out}, Wait: time.Second, MaxTasks: 1, WorkRoot: work,
		})
	}()
	if err := <-done; err != nil {
		t.Fatalf("runner: %v\n%s", err, out.String())
	}

	// The agent worked in a clone, and was told about the repo and the task.
	if !strings.Contains(agent.prompt, recipeRepo) || !strings.Contains(agent.prompt, "Add search") {
		t.Errorf("prompt:\n%s", agent.prompt)
	}
	if _, err := os.Stat(agent.dir); !os.IsNotExist(err) {
		t.Errorf("the clone %s is still there after the attempt (%v)", agent.dir, err)
	}

	// git clones authenticated with the read-only token for this repository.
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:ghs_200_ro_"+itoa(e.gh.repoID(recipeRepo))))
	auth := e.gh.gitAuthHeaders()
	if len(auth) == 0 || !slices.Contains(auth, wantAuth) {
		t.Fatalf("git requests' Authorization headers = %q, want %q", auth, wantAuth)
	}

	// jove opened the pull request from exactly what the agent changed.
	d := e.waitFor(1, "the pull request to open", prState(api.PROpen))
	if diff := d.AttemptLog[0].Diff; d.PR.Branch != "jove/recipe-app-1" || len(d.AttemptLog) != 1 ||
		!strings.Contains(diff, "+Now with search.") || !strings.Contains(diff, "deleted file mode") ||
		!strings.Contains(diff, "new file mode 120000") || strings.Contains(diff, "leak") {
		t.Fatalf("task: PR %+v, attempts %+v", d.PR, d.AttemptLog)
	}
	e.gh.inspect(recipeRepo, func(g *fakeGit) {
		got := map[string]any{}
		for _, en := range g.treeReqs[0] {
			got[en["path"].(string)] = en["content"]
			if en["path"] == "docs/search.go" && en["mode"] != "120000" {
				t.Errorf("the symbolic link went as %v", en)
			}
		}
		want := map[string]any{
			"search/search.go": "package search\n",
			"README.md":        "# recipe-app\n\nNow with search.\n",
			"docs/search.go":   "../search/search.go", // the link's target
			"old.txt":          nil,                   // deleted
		}
		if len(got) != len(want) {
			t.Fatalf("tree entries = %v", got)
		}
		for path, content := range want {
			if got[path] != content {
				t.Errorf("tree entry %s = %q, want %q", path, got[path], content)
			}
		}
		files := committed(g, d.PR.Branch)
		if _, ok := files["old.txt"]; ok || files["README.md"] != (fakeEntry{"100644", blobSHA([]byte("# recipe-app\n\nNow with search.\n"))}) ||
			files["scripts/build.sh"] != (fakeEntry{"100755", blobSHA([]byte("#!/bin/sh\ngo build\n"))}) ||
			files["docs/search.go"] != (fakeEntry{"120000", blobSHA([]byte("../search/search.go"))}) {
			t.Errorf("committed files = %v", files)
		}
		if p := g.pulls[0]; p.Title != "Add search" || p.Base != "main" || !strings.Contains(p.Body, "Added a search package") ||
			!strings.Contains(p.Body, "jove left out changes it can't send yet: leak (a symbolic link that points outside the repository).") {
			t.Errorf("pull request = %+v", p)
		}
		if g.refs["heads/main"] != g.base {
			t.Errorf("main moved")
		}
	})

	// Merging on GitHub finishes the task, once the server's next look
	// sees it.
	e.gh.setPull(recipeRepo, d.PR.Number, "closed", true, 1)
	e.waitFor(1, "the task to be done", func(d api.TaskDetail) bool { return d.Status == api.StatusDone })
	if !strings.Contains(out.String(), "✓ done weekend/recipe-app#1") {
		t.Errorf("runner output:\n%s", out.String())
	}
}

// syncWriter serializes writes from the runner's goroutines.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}
