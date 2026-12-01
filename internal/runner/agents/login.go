package agents

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// An agent can't work without its login, so a sandboxed agent reads a copy
// of it in the scratch home. If the agent refreshes it there, the copy goes
// back, but only after checking that it's still the member's login: a task
// must not be able to swap in another account (which would send the
// member's later sessions to someone else) or plant anything else.
//
// The login files are read only here, outside the sandbox, and never logged:
// their strings go to Box.Secret so the runner keeps them out of what it
// sends and prints.

// maxLoginBytes caps a login file; they're a few kilobytes.
const maxLoginBytes = 1 << 20

// loginCopy is one login file copied into the scratch home for a run.
type loginCopy struct {
	agent  string
	real   string // the member's file
	inside string // the copy in the scratch home
	home   string // the scratch home; the copy must still be inside it afterwards
	orig   []byte // the member's file as it was copied
	// check says whether the agent's version may replace orig. It must
	// refuse anything that isn't the same login, refreshed.
	check  func(orig, changed []byte) error
	secret func(string)
}

// copyLoginIn copies the member's login file real to inside, under the
// scratch home, readable only by the member. An error wrapping
// fs.ErrNotExist means the member has no such file.
func copyLoginIn(agent string, box *Box, real, inside string, check func(orig, changed []byte) error) (*loginCopy, error) {
	b, err := readLimited(real)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(inside), 0o700); err != nil {
		return nil, fmt.Errorf("couldn't prepare %s's login for the sandbox: %w", agent, err)
	}
	f, err := os.OpenFile(inside, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("couldn't prepare %s's login for the sandbox: %w", agent, err)
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("couldn't prepare %s's login for the sandbox: %w", agent, err)
	}
	l := &loginCopy{agent: agent, real: real, inside: inside, home: box.Home, orig: b, check: check, secret: box.secret}
	for _, s := range loginStrings(b) {
		l.secret(s)
	}
	return l, nil
}

// putBack copies the agent's version of the login back to the member's file
// if it changed and check accepts it, replacing the file atomically. It says
// what it did in log, never what the login holds.
func (l *loginCopy) putBack(log io.Writer) {
	saved, err := l.restore()
	switch {
	case err != nil:
		say(log, "didn't save %s's changed login back to %s: %v. If %s asks you to sign in again, do that once outside jove", l.agent, l.real, err, l.agent)
	case saved:
		say(log, "saved %s's refreshed login back to %s", l.agent, l.real)
	}
}

// restore does putBack's work and reports whether it replaced the file.
func (l *loginCopy) restore() (bool, error) {
	b, err := readInside(l.inside, l.home)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil // the agent removed its copy; the member's stays as it was
	}
	if err != nil {
		return false, err
	}
	if bytes.Equal(b, l.orig) {
		return false, nil
	}
	for _, s := range loginStrings(b) {
		l.secret(s)
	}
	if err := l.check(l.orig, b); err != nil {
		return false, err
	}
	cur, err := readLimited(l.real)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if !bytes.Equal(cur, l.orig) {
		return false, errors.New("it changed outside the task meanwhile, so jove kept that version")
	}
	return true, writeAtomic(l.real, b)
}

// readLimited reads a file the member owns, following symbolic links (a
// dotfile manager may have made one).
func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxLoginBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxLoginBytes {
		return nil, fmt.Errorf("%s is larger than a login file should be", path)
	}
	return b, nil
}

// readInside reads a file the sandboxed agent could have tampered with: it
// must be a regular file, not a link, and really inside the scratch home.
// Otherwise the runner, which isn't sandboxed, could be made to read a file
// the agent can't, such as an SSH key, and send it on.
func readInside(path, home string) ([]byte, error) {
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if !within(resolved, realHome) {
		return nil, fmt.Errorf("the agent replaced %s with a link out of the task's home", path)
	}
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("the agent replaced %s with something that isn't a file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(before, opened) {
		return nil, fmt.Errorf("the agent swapped %s while jove was reading it", path)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxLoginBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxLoginBytes {
		return nil, fmt.Errorf("%s is too large", path)
	}
	return b, nil
}

// writeAtomic replaces path (or the file it links to) with data, readable
// only by the member, through a temporary file in the same directory, so a
// crash never leaves a half-written login.
func writeAtomic(path string, data []byte) error {
	target, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		target = path
	} else if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".jove-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // after a successful rename there's nothing left to remove
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

// loginStrings are the values in a JSON login file worth keeping out of the
// changes: every string long enough to be a token or key. Timestamps and
// UUIDs (account ids) aren't secret and would only cause false alarms.
func loginStrings(b []byte) []string {
	var v any
	if json.Unmarshal(b, &v) != nil {
		// Not JSON: treat each long word as a secret.
		var out []string
		for _, w := range strings.Fields(string(b)) {
			if len(w) >= minSecretLen {
				out = append(out, w)
			}
		}
		return out
	}
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				walk(v[k])
			}
		case []any:
			for _, x := range v {
				walk(x)
			}
		case string:
			if len(v) >= minSecretLen && !strings.ContainsAny(v, " \t\n") && !notSecret(v) && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	walk(v)
	return out
}

const minSecretLen = 16

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func notSecret(s string) bool {
	if uuidRE.MatchString(s) {
		return true
	}
	_, err := time.Parse(time.RFC3339Nano, s)
	return err == nil
}

// sameLoginExcept is a check that accepts a changed login only when it's
// the same JSON apart from the values of the volatile keys (tokens and
// their expiry), at any depth. New or missing keys are refused.
func sameLoginExcept(volatile ...string) func(orig, changed []byte) error {
	return func(orig, changed []byte) error {
		var a, b any
		if err := json.Unmarshal(orig, &a); err != nil {
			return fmt.Errorf("the original isn't JSON: %w", err)
		}
		if err := json.Unmarshal(changed, &b); err != nil {
			return errors.New("the agent's version isn't valid JSON")
		}
		if path := firstDifference(a, b, "", volatile); path != "" {
			return fmt.Errorf("it changed more than its tokens (%s)", path)
		}
		return nil
	}
}

// firstDifference names the first place where a and b differ other than in
// a volatile key's value, or returns "" if there's none.
func firstDifference(a, b any, at string, volatile []string) string {
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if !aok || !bok {
		if reflect.DeepEqual(a, b) {
			return ""
		}
		return orRoot(at)
	}
	keys := map[string]bool{}
	for k := range am {
		keys[k] = true
	}
	for k := range bm {
		keys[k] = true
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	for _, k := range sorted {
		av, ina := am[k]
		bv, inb := bm[k]
		path := strings.TrimPrefix(at+"."+k, ".")
		if ina != inb {
			return path
		}
		if slices.Contains(volatile, k) {
			if _, isMap := av.(map[string]any); !isMap {
				continue
			}
		}
		if d := firstDifference(av, bv, path, volatile); d != "" {
			return d
		}
	}
	return ""
}

func orRoot(at string) string {
	if at == "" {
		return "the whole file"
	}
	return at
}
