package runner

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"jove.run/jove/internal/api"
)

// workspace is a fresh, shallow clone of a task's repository for the agent
// to work in.
type workspace struct {
	dir     string // the clone; the agent's working directory
	baseSHA string // the commit that was cloned
	config  []byte // .git/config as git wrote it when cloning
}

// clone shallow-clones the repository's default branch into a fresh
// directory under root. The token goes to git in its environment only.
func clone(ctx context.Context, root, name string, repo api.RepoAccess) (*workspace, error) {
	if err := CheckGit(); err != nil {
		return nil, err
	}
	if err := privateDir(root); err != nil {
		return nil, err
	}
	dir := filepath.Join(root, name)
	if err := os.RemoveAll(dir); err != nil { // left over from an earlier run
		return nil, fmt.Errorf("couldn't clear %s for a fresh clone: %w", dir, err)
	}

	args := []string{"clone", "--quiet", "--depth=1", "--single-branch", "--no-tags"}
	if repo.DefaultBranch != "" {
		args = append(args, "--branch="+repo.DefaultBranch)
	}
	args = append(args, "--", repo.CloneURL, dir)
	if _, err := git(ctx, root, nil, authConfig(repo.Token), nil, args...); err != nil {
		os.RemoveAll(dir)
		if ctx.Err() != nil {
			return nil, err
		}
		return nil, fmt.Errorf("couldn't clone %s: %s", repo.FullName, redact(err.Error(), repo.Token))
	}

	w := &workspace{dir: dir}
	out, err := w.git(ctx, nil, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		os.RemoveAll(dir)
		if ctx.Err() != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%s has no commits to start from yet. Push a first commit (a README is enough) and retry the task", repo.FullName)
	}
	w.baseSHA = strings.TrimSpace(string(out))
	if w.config, err = os.ReadFile(filepath.Join(dir, ".git", "config")); err != nil {
		os.RemoveAll(dir)
		return nil, fmt.Errorf("couldn't read the new clone's git config: %w", err)
	}
	return w, nil
}

var unsafeNameChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// workdirName names an attempt's clone: owner-name-<task>-<attempt>.
func workdirName(c api.Claim) string {
	project := unsafeNameChars.ReplaceAllString(strings.ReplaceAll(c.Task.Project, "/", "-"), "-")
	return fmt.Sprintf("%s-%d-%d", strings.Trim(project, ".-"), c.Task.Number, c.Attempt)
}

// git runs git on the clone. GIT_DIR is spelled out so git never follows
// something else the agent put at .git.
func (w *workspace) git(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	env := []string{"GIT_DIR=" + filepath.Join(w.dir, ".git"), "GIT_WORK_TREE=" + w.dir}
	var in io.Reader
	if stdin != nil {
		in = bytes.NewReader(stdin)
	}
	return git(ctx, w.dir, env, nil, in, args...)
}

// limits caps what a runner may send back. Tests shrink them.
type limits struct {
	files int // changed files
	bytes int // decoded contents of every changed file together
	total int // the whole complete request as JSON
}

var defaultLimits = limits{files: api.MaxChangedFiles, bytes: api.MaxChangesBytes, total: api.MaxCompleteBytes}

// collected is the agent's work as found in the clone.
type collected struct {
	changes *api.Changes
	left    []string // changes jove can't send, each with the reason
	fixed   bool     // the agent had changed the clone's git config; jove put it back
}

// collect finds every file the agent added, changed or deleted relative to
// the base commit, as git would commit it: .gitignore is respected, and
// .git never is. Symbolic links go as git stores them, their target as the
// content. What the contract can't carry (nested repositories, links that
// point outside the repository) is left out and listed instead.
func (w *workspace) collect(ctx context.Context, lim limits) (*collected, error) {
	res := &collected{}
	var err error
	if res.fixed, err = w.restoreGitDir(); err != nil {
		return nil, err
	}
	if _, err := w.git(ctx, nil, "add", "--all"); err != nil {
		return nil, fmt.Errorf("couldn't stage the agent's changes: %w", err)
	}
	entries, err := w.changed(ctx)
	if err != nil {
		return nil, err
	}

	var keep []entry
	var unstage []byte
	for _, e := range entries {
		why := e.unsupported()
		if why == "" && e.mode == modeSymlink && e.status != 'D' {
			if why, err = w.linkProblem(ctx, e); err != nil {
				return nil, err
			}
		}
		if why != "" {
			res.left = append(res.left, fmt.Sprintf("%s (%s)", e.path, why))
			unstage = append(append(unstage, e.path...), 0)
			continue
		}
		keep = append(keep, e)
	}
	if len(unstage) > 0 {
		// Put them back as they were in the base commit, so the diff
		// matches the files jove sends.
		if _, err := w.git(ctx, unstage, "reset", "--quiet", "--pathspec-from-file=-", "--pathspec-file-nul", w.baseSHA); err != nil {
			return nil, fmt.Errorf("couldn't leave out unsupported files: %w", err)
		}
	}
	if len(keep) > lim.files {
		return nil, fmt.Errorf("the agent changed %d files, and jove can send at most %d. Split the task into smaller ones, or check that build output and dependencies are in .gitignore", len(keep), lim.files)
	}

	files, err := w.contents(ctx, keep, lim.bytes)
	if err != nil {
		return nil, err
	}
	diff, err := w.git(ctx, nil, "diff", "--cached", "--no-renames", "--no-color", "--no-ext-diff", "--no-textconv",
		"--src-prefix=a/", "--dst-prefix=b/", w.baseSHA, "--")
	if err != nil {
		return nil, fmt.Errorf("couldn't diff the agent's changes: %w", err)
	}
	res.changes = &api.Changes{BaseSHA: w.baseSHA, Files: files, Diff: clipDiff(diff)}
	return res, nil
}

// clipDiff keeps a big diff from crowding the files out of the request. The
// server keeps only api.MaxDiffBytes of it for review (the pull request has
// the rest), so anything much past that is cut at a line break. It keeps a
// little over the limit so the server still sees, and says, that it's cut.
func clipDiff(diff []byte) string {
	limit := api.MaxDiffBytes + 4<<10
	if len(diff) <= limit {
		return string(diff)
	}
	cut := diff[:limit]
	if i := bytes.LastIndexByte(cut, '\n'); i > 0 {
		cut = cut[:i+1]
	}
	return string(cut)
}

// entry is one changed path, from `git diff --raw`.
type entry struct {
	path    string
	status  byte   // A, D, M or T
	mode    string // the new mode; 000000 when deleted
	blobSHA string // the new content's blob
}

const (
	modeFile       = "100644"
	modeExecutable = "100755"
	modeSymlink    = "120000"
)

func (e entry) unsupported() string {
	switch {
	case !utf8.ValidString(e.path):
		return "its name isn't valid UTF-8"
	case hasGitDir(e.path):
		return "it's inside a .git directory"
	case e.status == 'D':
		return ""
	case e.mode == "160000":
		return "a nested git repository"
	case e.mode != modeFile && e.mode != modeExecutable && e.mode != modeSymlink:
		return "an unsupported file type"
	}
	return ""
}

// linkProblem reads a symbolic link's target from git's index and says why
// the server won't take it (see api.LinkProblem), or returns "".
func (w *workspace) linkProblem(ctx context.Context, e entry) (string, error) {
	target, err := w.git(ctx, nil, "cat-file", "blob", e.blobSHA)
	if err != nil {
		return "", fmt.Errorf("couldn't read the symbolic link %s: %w", e.path, err)
	}
	if problem := api.LinkProblem(e.path, string(target)); problem != "" {
		return "a symbolic link that " + problem, nil
	}
	return "", nil
}

func hasGitDir(path string) bool {
	for _, part := range strings.Split(path, "/") {
		if strings.EqualFold(part, ".git") {
			return true
		}
	}
	return false
}

// changed lists the staged changes against the base commit, without
// pairing deletions and additions up as renames.
func (w *workspace) changed(ctx context.Context) ([]entry, error) {
	out, err := w.git(ctx, nil, "diff", "--cached", "--raw", "-z", "--no-renames", "--no-abbrev", w.baseSHA, "--")
	if err != nil {
		return nil, fmt.Errorf("couldn't list the agent's changes: %w", err)
	}
	var entries []entry
	fields := strings.Split(string(out), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		meta, path := fields[i], fields[i+1]
		// :<old mode> <new mode> <old sha> <new sha> <status>
		parts := strings.Fields(strings.TrimPrefix(meta, ":"))
		if !strings.HasPrefix(meta, ":") || len(parts) != 5 || parts[4] == "" {
			return nil, fmt.Errorf("couldn't read git's list of changes (unexpected %q)", meta)
		}
		status := parts[4][0]
		if !strings.ContainsRune("ADMT", rune(status)) {
			return nil, fmt.Errorf("git reported %s with status %q, which jove doesn't expect", path, parts[4])
		}
		entries = append(entries, entry{path: path, status: status, mode: parts[1], blobSHA: parts[3]})
	}
	return entries, nil
}

// contents turns entries into file changes, reading each new file from
// git's index: that's exactly what git would commit.
func (w *workspace) contents(ctx context.Context, entries []entry, maxBytes int) ([]api.FileChange, error) {
	files := make([]api.FileChange, 0, len(entries))
	var want []byte
	for _, e := range entries {
		if e.status != 'D' {
			want = append(append(want, e.blobSHA...), '\n')
		}
	}
	var sizes []int
	if len(want) > 0 {
		out, err := w.git(ctx, want, "cat-file", "--batch-check")
		if err != nil {
			return nil, fmt.Errorf("couldn't read the changed files: %w", err)
		}
		total := 0
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			parts := strings.Fields(line)
			if len(parts) != 3 || parts[1] != "blob" {
				return nil, fmt.Errorf("couldn't read a changed file from git (%q)", line)
			}
			n, _ := strconv.Atoi(parts[2])
			sizes = append(sizes, n)
			total += n
		}
		if total > maxBytes {
			return nil, fmt.Errorf("the changed files add up to %s, and jove can send at most %s. Split the task into smaller ones, or keep large generated files out of the change", size(total), size(maxBytes))
		}
	}
	var blobs []byte
	if len(want) > 0 {
		var err error
		if blobs, err = w.git(ctx, want, "cat-file", "--batch"); err != nil {
			return nil, fmt.Errorf("couldn't read the changed files: %w", err)
		}
	}
	for _, e := range entries {
		if e.status == 'D' {
			files = append(files, api.FileChange{Path: e.path, Deleted: true})
			continue
		}
		// <sha> blob <size>\n<content>\n
		nl := bytes.IndexByte(blobs, '\n')
		if nl < 0 {
			return nil, errors.New("couldn't read the changed files: git's output ended early")
		}
		n := sizes[0]
		sizes = sizes[1:]
		blobs = blobs[nl+1:]
		if len(blobs) < n+1 {
			return nil, errors.New("couldn't read the changed files: git's output ended early")
		}
		files = append(files, api.FileChange{
			Path:    e.path,
			Mode:    e.mode,
			Content: base64.StdEncoding.EncodeToString(blobs[:n]),
		})
		blobs = blobs[n+1:]
	}
	return files, nil
}

// restoreGitDir puts back the git config the clone started with before jove
// runs git there again: an agent could have added settings that make git run
// commands. It reports whether anything needed putting back.
func (w *workspace) restoreGitDir() (bool, error) {
	gitDir := filepath.Join(w.dir, ".git")
	if fi, err := os.Lstat(gitDir); err != nil || !fi.IsDir() {
		return false, errors.New("the agent removed or replaced the clone's .git directory, so jove can't tell what it changed")
	}
	fixed := false
	config := filepath.Join(gitDir, "config")
	if fi, err := os.Lstat(config); err != nil || !fi.Mode().IsRegular() || !sameContent(config, w.config) {
		if err := os.Remove(config); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("couldn't restore the clone's git config: %w", err)
		}
		if err := os.WriteFile(config, w.config, 0o644); err != nil {
			return false, fmt.Errorf("couldn't restore the clone's git config: %w", err)
		}
		fixed = true
	}
	// Files that would make git read config from somewhere else.
	for _, name := range []string{"commondir", "config.worktree"} {
		if err := os.Remove(filepath.Join(gitDir, name)); err == nil {
			fixed = true
		}
	}
	return fixed, nil
}

func sameContent(path string, want []byte) bool {
	got, err := os.ReadFile(path)
	return err == nil && bytes.Equal(got, want)
}

// size formats n bytes for people.
func size(n int) string {
	switch {
	case n >= 1<<20:
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MB"
	case n >= 1<<10:
		return strconv.FormatFloat(float64(n)/(1<<10), 'f', 1, 64) + " KB"
	}
	return strconv.Itoa(n) + " bytes"
}
