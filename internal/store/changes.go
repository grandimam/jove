package store

import (
	"encoding/base64"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"jove.run/jove/internal/api"
)

const (
	maxPathLen = 4096
	// maxDiffBytes is how much of an attempt's diff jove keeps for review.
	// The pull request on GitHub always has all of it.
	maxDiffBytes = 1 << 20
)

// changes is an api.Changes that passed validation, with file contents
// decoded.
type changes struct {
	baseSHA string
	files   []changedFile
	diff    string
}

type changedFile struct {
	path    string
	mode    string // "" when deleted
	content []byte
	deleted bool
}

// validateChanges checks what a runner sent back before jove commits it to
// someone's repository: only regular files, only inside the repository,
// never inside .git, within the size limits.
func validateChanges(c *api.Changes) (changes, error) {
	if len(c.Files) > api.MaxChangedFiles {
		return changes{}, errorf(ErrInvalid, "the agent changed %d files; jove takes at most %d in one task", len(c.Files), api.MaxChangedFiles)
	}
	if !isCommitSHA(c.BaseSHA) {
		return changes{}, errorf(ErrInvalid, "base_sha %q should be the full 40-character SHA of the commit the runner cloned", c.BaseSHA)
	}
	out := changes{baseSHA: strings.ToLower(c.BaseSHA), diff: clipDiff(c.Diff)}
	seen := make(map[string]bool, len(c.Files))
	total := 0
	for i, f := range c.Files {
		if f.Path == "" {
			return changes{}, errorf(ErrInvalid, "file %d in changes has no path", i+1)
		}
		if err := validPath(f.Path); err != nil {
			return changes{}, err
		}
		if seen[f.Path] {
			return changes{}, errorf(ErrInvalid, "%s is listed twice in changes", f.Path)
		}
		seen[f.Path] = true
		if f.Deleted {
			if f.Mode != "" || f.Content != "" {
				return changes{}, errorf(ErrInvalid, "%s is deleted, so it can't have a mode or content", f.Path)
			}
			out.files = append(out.files, changedFile{path: f.Path, deleted: true})
			continue
		}
		if f.Mode != "100644" && f.Mode != "100755" {
			return changes{}, errorf(ErrInvalid, "%s has mode %q; jove only commits regular files, mode 100644 or 100755", f.Path, f.Mode)
		}
		content, err := base64.StdEncoding.DecodeString(f.Content)
		if err != nil {
			return changes{}, errorf(ErrInvalid, "the content of %s isn't valid base64", f.Path)
		}
		if total += len(content); total > api.MaxChangesBytes {
			return changes{}, errorf(ErrInvalid, "the changed files add up to more than %d MB; jove takes at most that much from one task", api.MaxChangesBytes>>20)
		}
		out.files = append(out.files, changedFile{path: f.Path, mode: f.Mode, content: content})
	}
	return out, nil
}

// validPath accepts a clean, slash-separated path inside the repository.
func validPath(p string) error {
	switch {
	case len(p) > maxPathLen:
		return errorf(ErrInvalid, "a changed file's path is longer than %d bytes", maxPathLen)
	case strings.ContainsAny(p, "\x00\\"):
		return errorf(ErrInvalid, "%q has a NUL or a backslash in it; paths in changes use forward slashes", p)
	case strings.HasPrefix(p, "/"):
		return errorf(ErrInvalid, "%s should be relative to the repository root, without a leading /", p)
	case path.Clean(p) != p:
		return errorf(ErrInvalid, "%s isn't a clean path (no ./, //, trailing / or ..)", p)
	}
	for _, part := range strings.Split(p, "/") {
		switch {
		case part == "." || part == "..":
			return errorf(ErrInvalid, "%s points outside the repository", p)
		case strings.EqualFold(part, ".git"):
			return errorf(ErrInvalid, "%s is inside .git; jove only commits files in the working tree", p)
		}
	}
	return nil
}

func isCommitSHA(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range s {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
			return false
		}
	}
	return true
}

// clipDiff keeps the first maxDiffBytes of a diff, cut at a line break.
func clipDiff(d string) string {
	if len(d) <= maxDiffBytes {
		return d
	}
	cut := strings.LastIndexByte(d[:maxDiffBytes], '\n') + 1
	if cut == 0 {
		cut = maxDiffBytes
		for cut > 0 && !utf8.RuneStart(d[cut]) {
			cut--
		}
	}
	return d[:cut] + "\n[jove kept the first " + strconv.Itoa(maxDiffBytes>>20) + " MB of this diff; the pull request has all of it]\n"
}
