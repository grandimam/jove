package server_test

import (
	"net/http"
	"net/http/cgi"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// serveGit answers git's smart HTTP protocol for the bare repositories under
// f.gitRoot, the way github.com serves clones. Requests that aren't for a
// repository (or when no root is set) get a 404.
func (f *fakeGH) serveGit(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	root := f.gitRoot
	f.gitAuth = append(f.gitAuth, r.Header.Get("Authorization"))
	f.mu.Unlock()
	if root == "" || !strings.Contains(r.URL.Path, ".git/") {
		http.NotFound(w, r)
		return
	}
	git, err := exec.LookPath("git")
	if err != nil {
		http.Error(w, "git isn't installed", http.StatusInternalServerError)
		return
	}
	(&cgi.Handler{
		Path: git, Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"},
	}).ServeHTTP(w, r)
}

// hostRepo makes full a real repository served at <fake>/<full>.git, with
// one commit holding files (path → content; a "+x " prefix marks a file
// executable). It imports that commit into the fake's git data, so jove
// builds pull requests on the same base the runner cloned.
func (f *fakeGH) hostRepo(t *testing.T, full string, files map[string]string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git isn't installed")
	}
	root := t.TempDir()
	work := t.TempDir()
	raw := func(dir string, args ...string) []byte {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %s: %v", strings.Join(args, " "), err)
		}
		return out
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		return strings.TrimSpace(string(raw(dir, args...)))
	}
	git(work, "init", "-q", "-b", "main")
	for path, content := range files {
		mode := os.FileMode(0o644)
		if c, ok := strings.CutPrefix(content, "+x "); ok {
			content, mode = c, 0o755
		}
		p := filepath.Join(work, filepath.FromSlash(path))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	git(work, "add", "-A")
	git(work, "commit", "-q", "-m", "Initial commit")
	bare := filepath.Join(root, filepath.FromSlash(full)+".git")
	git(work, "clone", "-q", "--bare", work, bare)

	head := git(bare, "rev-parse", "HEAD")
	tree := git(bare, "rev-parse", "HEAD^{tree}")
	entries := map[string]fakeEntry{}
	blobs := map[string][]byte{}
	for _, line := range strings.Split(git(bare, "ls-tree", "-r", "HEAD"), "\n") {
		meta, path, _ := strings.Cut(line, "\t") // "<mode> blob <sha>"
		fields := strings.Fields(meta)
		entries[path] = fakeEntry{fields[0], fields[2]}
		blobs[fields[2]] = raw(bare, "cat-file", "blob", fields[2])
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	g := f.repo(full)
	if g == nil {
		t.Fatalf("the fake has no repository %s", full)
	}
	for sha, b := range blobs {
		g.blobs[sha] = b
	}
	g.trees[tree] = entries
	g.commits[head] = fakeCommit{tree: tree, message: "Initial commit"}
	g.refs["heads/main"] = head
	g.base = head
	f.gitRoot = root
}

// gitAuthHeaders is the Authorization header of every git request so far.
func (f *fakeGH) gitAuthHeaders() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.gitAuth...)
}
