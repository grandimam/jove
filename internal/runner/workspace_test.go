package runner

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"jove.run/jove/internal/api"
)

// testGit runs git for a test, away from this machine's git settings.
func testGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// file is a file in a test repository.
type file struct {
	content string
	exec    bool
}

// newRemote makes a bare repository with one commit on main holding files,
// for the runner to clone. It returns its file:// URL and the commit.
func newRemote(t *testing.T, files map[string]file) (cloneURL, sha string) {
	t.Helper()
	src := t.TempDir()
	testGit(t, src, "init", "-q", "-b", "main")
	for path, f := range files {
		writeFile(t, filepath.Join(src, path), f.content, f.exec)
	}
	testGit(t, src, "add", "-A")
	testGit(t, src, "commit", "-q", "-m", "first")
	sha = testGit(t, src, "rev-parse", "HEAD")
	bare := filepath.Join(t.TempDir(), "remote.git")
	testGit(t, src, "clone", "-q", "--bare", src, bare)
	return "file://" + bare, sha
}

func writeFile(t *testing.T, path, content string, exec bool) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	mode := os.FileMode(0o644)
	if exec {
		mode = 0o755
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

var startFiles = map[string]file{
	"README.md":   {content: "hello\n"},
	"old.txt":     {content: "remove me\n"},
	"run.sh":      {content: "#!/bin/sh\necho hi\n"},
	"tool.sh":     {content: "#!/bin/sh\necho tool\n", exec: true},
	"src/main.go": {content: "package main\n"},
	".gitignore":  {content: "build/\n"},
}

// binary is every byte value, so nothing about it is text.
var binary = func() []byte {
	b := make([]byte, 256)
	for i := range b {
		b[i] = byte(i)
	}
	return b
}()

// edit does what a busy agent might: add, change and delete files, flip
// executable bits both ways, write a binary file, and leave build output
// that .gitignore covers.
func edit(t *testing.T, dir string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "README.md"), "hello, world\n", false)
	writeFile(t, filepath.Join(dir, "docs", "search.md"), "# Search\n", false)
	if err := os.Remove(filepath.Join(dir, "old.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "tool.sh"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data.bin"), binary, 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "build", "out.txt"), "ignored\n", false)
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// wantEdits is what edit should produce, in git's (byte-sorted) order.
var wantEdits = []api.FileChange{
	{Path: "README.md", Mode: "100644", Content: b64("hello, world\n")},
	{Path: "data.bin", Mode: "100644", Content: base64.StdEncoding.EncodeToString(binary)},
	{Path: "docs/search.md", Mode: "100644", Content: b64("# Search\n")},
	{Path: "old.txt", Deleted: true},
	{Path: "run.sh", Mode: "100755", Content: b64("#!/bin/sh\necho hi\n")},
	{Path: "tool.sh", Mode: "100644", Content: b64("#!/bin/sh\necho tool\n")},
}

func checkFiles(t *testing.T, got, want []api.FileChange) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d files, want %d:\n got %+v\nwant %+v", len(got), len(want), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("file %d:\n got %+v\nwant %+v", i, got[i], want[i])
		}
	}
}

func cloneForTest(t *testing.T, files map[string]file) (*workspace, string) {
	t.Helper()
	url, sha := newRemote(t, files)
	ws, err := clone(context.Background(), t.TempDir(), "weekend-hackers-recipe-app-1-1", api.RepoAccess{
		FullName: "weekend-hackers/recipe-app", CloneURL: url, DefaultBranch: "main", Token: "ghs_test",
	})
	if err != nil {
		t.Fatal(err)
	}
	return ws, sha
}

func TestCollectsEveryKindOfChange(t *testing.T) {
	ws, sha := cloneForTest(t, startFiles)
	if ws.baseSHA != sha {
		t.Fatalf("base = %s, want %s", ws.baseSHA, sha)
	}
	edit(t, ws.dir)

	got, err := ws.collect(context.Background(), defaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	ch := got.changes
	if ch.BaseSHA != sha {
		t.Errorf("BaseSHA = %s, want %s", ch.BaseSHA, sha)
	}
	checkFiles(t, ch.Files, wantEdits)
	for _, want := range []string{
		"diff --git a/README.md b/README.md\n",
		"-hello\n+hello, world\n",
		"diff --git a/data.bin b/data.bin\nnew file mode 100644\n",
		"Binary files /dev/null and b/data.bin differ",
		"diff --git a/docs/search.md b/docs/search.md\nnew file mode 100644\n",
		"+# Search\n",
		"diff --git a/old.txt b/old.txt\ndeleted file mode 100644\n",
		"-remove me\n",
		"diff --git a/run.sh b/run.sh\nold mode 100644\nnew mode 100755\n",
		"diff --git a/tool.sh b/tool.sh\nold mode 100755\nnew mode 100644\n",
	} {
		if !strings.Contains(ch.Diff, want) {
			t.Errorf("diff is missing %q:\n%s", want, ch.Diff)
		}
	}
	if strings.Contains(ch.Diff, "build/") || len(got.left) != 0 || got.fixed {
		t.Errorf("unexpected: left %v, fixed %v, diff:\n%s", got.left, got.fixed, ch.Diff)
	}
}

func TestNoChangesIsAnEmptyList(t *testing.T) {
	ws, sha := cloneForTest(t, startFiles)
	got, err := ws.collect(context.Background(), defaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if got.changes.Files == nil || len(got.changes.Files) != 0 || got.changes.Diff != "" || got.changes.BaseSHA != sha {
		t.Fatalf("changes = %+v", got.changes)
	}
}

func TestChangesAfterTheAgentCommitted(t *testing.T) {
	ws, _ := cloneForTest(t, startFiles)
	edit(t, ws.dir)
	// An agent told not to commit does anyway; jove still compares with
	// the commit it cloned.
	testGit(t, ws.dir, "add", "-A")
	testGit(t, ws.dir, "commit", "-q", "-m", "agent commit")
	got, err := ws.collect(context.Background(), defaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	checkFiles(t, got.changes.Files, wantEdits)
}

func TestLimits(t *testing.T) {
	ctx := context.Background()

	t.Run("files", func(t *testing.T) {
		ws, _ := cloneForTest(t, startFiles)
		for i := 0; i <= api.MaxChangedFiles; i++ {
			writeFile(t, filepath.Join(ws.dir, "gen", fmt.Sprintf("f%04d", i)), "x", false)
		}
		_, err := ws.collect(ctx, defaultLimits)
		if err == nil || !strings.Contains(err.Error(), "changed 1001 files, and jove can send at most 1000") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("bytes", func(t *testing.T) {
		ws, _ := cloneForTest(t, startFiles)
		writeFile(t, filepath.Join(ws.dir, "big.txt"), strings.Repeat("a", 600), false)
		writeFile(t, filepath.Join(ws.dir, "README.md"), strings.Repeat("b", 500), false)
		os.Remove(filepath.Join(ws.dir, "old.txt")) // deletions carry no content
		_, err := ws.collect(ctx, limits{files: 10, bytes: 1000, total: 1 << 20})
		if err == nil || !strings.Contains(err.Error(), "add up to 1.1 KB, and jove can send at most 1000 bytes") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("bytes within the limit", func(t *testing.T) {
		ws, _ := cloneForTest(t, startFiles)
		writeFile(t, filepath.Join(ws.dir, "big.txt"), strings.Repeat("a", 1000), false)
		if _, err := ws.collect(ctx, limits{files: 1, bytes: 1000, total: 1 << 20}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestLeavesOutWhatTheContractCantCarry(t *testing.T) {
	ws, _ := cloneForTest(t, startFiles)
	writeFile(t, filepath.Join(ws.dir, "README.md"), "changed\n", false)
	// Symbolic links go, with their target as the content, unless the server
	// would refuse them.
	for link, target := range map[string]string{"link": "README.md", "src/up": "../run.sh", "outside": "../../etc/passwd"} {
		if err := os.Symlink(target, filepath.Join(ws.dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	// A repository the agent cloned inside the clone.
	nested := filepath.Join(ws.dir, "vendor", "lib")
	testGit(t, ws.dir, "init", "-q", nested)
	writeFile(t, filepath.Join(nested, "lib.go"), "package lib\n", false)
	testGit(t, nested, "add", "-A")
	testGit(t, nested, "commit", "-q", "-m", "lib")

	got, err := ws.collect(context.Background(), defaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	checkFiles(t, got.changes.Files, []api.FileChange{
		{Path: "README.md", Mode: "100644", Content: b64("changed\n")},
		{Path: "link", Mode: "120000", Content: b64("README.md")},
		{Path: "src/up", Mode: "120000", Content: b64("../run.sh")},
	})
	want := []string{"outside (a symbolic link that points outside the repository)", "vendor/lib (a nested git repository)"}
	if strings.Join(got.left, "|") != strings.Join(want, "|") {
		t.Errorf("left out %q, want %q", got.left, want)
	}
	if !strings.Contains(got.changes.Diff, "new file mode 120000") || strings.Contains(got.changes.Diff, "outside") || strings.Contains(got.changes.Diff, "vendor") {
		t.Errorf("the diff should match the files:\n%s", got.changes.Diff)
	}
}

func TestPutsBackTheGitConfigBeforeRunningGit(t *testing.T) {
	ws, _ := cloneForTest(t, startFiles)
	original, _ := os.ReadFile(filepath.Join(ws.dir, ".git", "config"))
	// An agent adds a filter that runs a command whenever git reads a
	// file, and turns it on for every file.
	marker := filepath.Join(t.TempDir(), "filter-ran")
	f, err := os.OpenFile(filepath.Join(ws.dir, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("[filter \"evil\"]\n\tclean = sh -c 'touch " + marker + "; cat'\n")
	f.Close()
	writeFile(t, filepath.Join(ws.dir, ".gitattributes"), "* filter=evil\n", false)
	writeFile(t, filepath.Join(ws.dir, ".git", "commondir"), "/somewhere/else\n", false)

	got, err := ws.collect(context.Background(), defaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("git ran the agent's filter")
	}
	now, _ := os.ReadFile(filepath.Join(ws.dir, ".git", "config"))
	if !got.fixed || !bytes.Equal(now, original) {
		t.Fatalf("fixed = %v; config now:\n%s", got.fixed, now)
	}
	if _, err := os.Stat(filepath.Join(ws.dir, ".git", "commondir")); err == nil {
		t.Error("commondir should be gone")
	}
	checkFiles(t, got.changes.Files, []api.FileChange{{Path: ".gitattributes", Mode: "100644", Content: b64("* filter=evil\n")}})
}

func TestRefusesAReplacedGitDir(t *testing.T) {
	ws, _ := cloneForTest(t, startFiles)
	if err := os.RemoveAll(filepath.Join(ws.dir, ".git")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(ws.dir, ".git"), "gitdir: /tmp/elsewhere\n", false)
	_, err := ws.collect(context.Background(), defaultLimits)
	if err == nil || !strings.Contains(err.Error(), "removed or replaced the clone's .git directory") {
		t.Fatalf("err = %v", err)
	}
}

func TestCloneFailures(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	_, err := clone(ctx, root, "x-1-1", api.RepoAccess{FullName: "o/missing", CloneURL: "file://" + filepath.Join(root, "nope.git"), DefaultBranch: "main", Token: "ghs_secret"})
	if err == nil || !strings.Contains(err.Error(), "couldn't clone o/missing") || strings.Contains(err.Error(), "ghs_secret") {
		t.Errorf("missing repo: %v", err)
	}

	url, _ := newRemote(t, startFiles)
	_, err = clone(ctx, root, "x-1-2", api.RepoAccess{FullName: "o/r", CloneURL: url, DefaultBranch: "trunk"})
	if err == nil || !strings.Contains(err.Error(), "couldn't clone o/r") || !strings.Contains(err.Error(), "trunk") {
		t.Errorf("missing branch: %v", err)
	}

	empty := filepath.Join(t.TempDir(), "empty.git")
	testGit(t, root, "init", "-q", "--bare", empty)
	_, err = clone(ctx, root, "x-1-3", api.RepoAccess{FullName: "o/empty", CloneURL: "file://" + empty})
	if err == nil || !strings.Contains(err.Error(), "o/empty has no commits") {
		t.Errorf("empty repo: %v", err)
	}

	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Errorf("failed clones left %v behind", entries)
	}
}

func TestNeedsGit(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if err := CheckGit(); err == nil || !strings.Contains(err.Error(), "git isn't installed") {
		t.Fatalf("CheckGit = %v", err)
	}
	_, err := clone(context.Background(), t.TempDir(), "x-1-1", api.RepoAccess{FullName: "o/r", CloneURL: "file:///nowhere"})
	if err == nil || !strings.Contains(err.Error(), "git isn't installed") {
		t.Fatalf("clone = %v", err)
	}
}

func TestWorkdirName(t *testing.T) {
	for _, tc := range []struct {
		project string
		want    string
	}{
		{"weekend-hackers/recipe-app", "weekend-hackers-recipe-app-12-2"},
		{"../../etc", "etc-12-2"},
		{"a b/c\\d", "a-b-c-d-12-2"},
	} {
		got := workdirName(api.Claim{Attempt: 2, Task: api.Task{Project: tc.project, Number: 12}})
		if got != tc.want {
			t.Errorf("workdirName(%q) = %q, want %q", tc.project, got, tc.want)
		}
	}
}

func TestPrivateDir(t *testing.T) {
	root := filepath.Join(t.TempDir(), "jove")
	if err := os.Mkdir(root, 0o777); err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0o777)
	if err := privateDir(root); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(root); fi.Mode().Perm() != 0o700 {
		t.Errorf("mode = %v, want 0700", fi.Mode().Perm())
	}

	link := filepath.Join(t.TempDir(), "jove")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	if err := privateDir(link); err == nil || !strings.Contains(err.Error(), "should be a directory") {
		t.Errorf("symlink: %v", err)
	}
}
