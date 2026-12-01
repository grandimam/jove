package runner

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"jove.run/jove/internal/api"
)

// A task can tell the agent to paste what it can read into a file: in the
// sandbox, its own login; without one, anything on the machine. So before
// sending anything, the runner looks through the changed files, the diff and
// the summary for the login's actual strings and for things that look like
// credentials, and refuses to send on a match. It names the file, never the
// secret. Copies that were already in the repository (a test fixture, say)
// don't count.
//
// This catches pasting, not every encoding a determined task could choose;
// see docs/sandbox.md.

// secretSet holds strings that must never leave this machine: the agent's
// login and the repository's access token. It's safe for concurrent use.
type secretSet struct {
	mu   sync.Mutex
	list []secret
}

type secret struct{ value, what string }

// minSecret is the shortest string worth looking for: shorter ones would
// match by accident.
const minSecret = 8

func newSecrets(c api.Claim) *secretSet {
	s := &secretSet{}
	if c.Repo != nil {
		s.add(c.Repo.Token, "the repository's access token")
		s.add(base64.StdEncoding.EncodeToString([]byte("x-access-token:"+c.Repo.Token)), "the repository's access token")
	}
	return s
}

func (s *secretSet) add(value, what string) {
	value = strings.TrimSpace(value)
	if len(value) < minSecret {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.list {
		if x.value == value {
			return
		}
	}
	s.list = append(s.list, secret{value, what})
}

func (s *secretSet) all() []secret {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]secret(nil), s.list...)
}

// redact hides every known secret, and anything that looks like a
// credential, in text meant for people: progress lines and error messages.
func (s *secretSet) redact(text string) string {
	for _, x := range s.all() {
		text = strings.ReplaceAll(text, x.value, "[redacted]")
	}
	for _, p := range credentialPatterns {
		text = p.re.ReplaceAllStringFunc(text, func(m string) string {
			if p.looksReal(m) {
				return "[redacted]"
			}
			return m
		})
	}
	return text
}

// redactedError keeps secrets out of an error that goes to the server and
// the runner's output.
type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }

func (s *secretSet) redactError(err error) error {
	if err == nil {
		return nil
	}
	if msg := s.redact(err.Error()); msg != err.Error() {
		return &redactedError{msg: msg, err: err}
	}
	return err
}

// credentialPattern is a kind of credential recognizable by its shape.
type credentialPattern struct {
	what string
	re   *regexp.Regexp
	// random, if set, requires a match to mix digits, upper and lower case
	// after its prefix, as real keys do, so "sk-spinner-container" in a
	// stylesheet doesn't count.
	random bool
	// examples are published sample values that aren't real.
	examples []string
}

var credentialPatterns = []credentialPattern{
	{what: "a GitHub token", re: regexp.MustCompile(`\b(?:ghp|gho|ghs|ghu|ghr)_[A-Za-z0-9]{36,}`)},
	{what: "a GitHub token", re: regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{22,}`)},
	{what: "an Anthropic key or token", re: regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}`), random: true},
	{what: "an OpenAI key", re: regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`), random: true},
	{what: "an AWS access key", re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), examples: []string{"AKIAIOSFODNN7EXAMPLE"}},
	{what: "a private key", re: regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----`)},
	{what: "a jove token", re: regexp.MustCompile(`\bj[srdti]_[A-Za-z0-9_-]{40,}`), random: true},
}

func (p credentialPattern) looksReal(m string) bool {
	for _, e := range p.examples {
		if m == e {
			return false
		}
	}
	if !p.random {
		return true
	}
	var digit, upper, lower bool
	for _, r := range m[3:] { // after "sk-" or "jr_"
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r >= 'A' && r <= 'Z':
			upper = true
		case r >= 'a' && r <= 'z':
			lower = true
		}
	}
	return digit && upper && lower
}

// credentialMatch is one credential-looking string found in some text.
type credentialMatch struct{ text, what string }

func findCredentials(b []byte) []credentialMatch {
	var out []credentialMatch
	for _, p := range credentialPatterns {
		for _, m := range p.re.FindAll(b, -1) {
			if p.looksReal(string(m)) {
				out = append(out, credentialMatch{string(m), p.what})
			}
		}
	}
	return out
}

// leakError is a refusal to send: it says where, never what.
func leakError(where, what string) error {
	return fmt.Errorf("jove didn't send the changes: %s contains %s. jove never sends credentials; if it's not real, change it so it doesn't look like one, and retry the task", where, what)
}

// checkSecrets refuses to send a result whose files, diff or summary hold a
// known secret, or a credential-looking string that isn't already in the
// repository at the base commit.
func checkSecrets(ctx context.Context, ws *workspace, req api.CompleteRequest, secrets *secretSet) error {
	known := secrets.all()
	findKnown := func(b []byte) string {
		for _, x := range known {
			if bytes.Contains(b, []byte(x.value)) {
				return x.what
			}
		}
		return ""
	}
	if what := findKnown([]byte(req.Summary)); what != "" {
		return leakError("the agent's summary", what)
	}
	if m := findCredentials([]byte(req.Summary)); len(m) > 0 {
		return leakError("the agent's summary", m[0].what)
	}
	if req.Changes == nil {
		return nil
	}

	// Credentials already in a file at the base commit were the
	// repository's, not the agent's; the diff may show them too.
	allowed := map[string]bool{}
	for _, f := range req.Changes.Files {
		if f.Deleted {
			continue
		}
		content, err := base64.StdEncoding.DecodeString(f.Content)
		if err != nil {
			return fmt.Errorf("couldn't check %s before sending it: %w", f.Path, err)
		}
		if what := findKnown(content); what != "" {
			return leakError(f.Path, what)
		}
		found := findCredentials(content)
		if len(found) == 0 {
			continue
		}
		base, err := ws.baseContent(ctx, f.Path)
		if err != nil {
			return err
		}
		for _, m := range found {
			if !bytes.Contains(base, []byte(m.text)) {
				return leakError(f.Path, m.what)
			}
			allowed[m.text] = true
		}
	}

	diff := []byte(req.Changes.Diff)
	if what := findKnown(diff); what != "" {
		return leakError("the diff of "+diffFileOf(diff, findIndex(diff, known)), what)
	}
	for _, line := range bytes.Split(diff, []byte("\n")) {
		if !bytes.HasPrefix(line, []byte("+")) || bytes.HasPrefix(line, []byte("+++")) {
			continue // only what the change adds
		}
		for _, m := range findCredentials(line) {
			if !allowed[m.text] {
				return leakError("the diff of "+diffFileOf(diff, bytes.Index(diff, line)), m.what)
			}
		}
	}
	return nil
}

func findIndex(b []byte, known []secret) int {
	for _, x := range known {
		if i := bytes.Index(b, []byte(x.value)); i >= 0 {
			return i
		}
	}
	return -1
}

// diffFileOf names the file whose part of a diff holds offset at.
func diffFileOf(diff []byte, at int) string {
	if at < 0 {
		return "a file"
	}
	i := bytes.LastIndex(diff[:at], []byte("diff --git a/"))
	if i < 0 {
		return "a file"
	}
	line := diff[i+len("diff --git a/"):]
	if nl := bytes.IndexByte(line, '\n'); nl >= 0 {
		line = line[:nl]
	}
	if j := bytes.Index(line, []byte(" b/")); j >= 0 {
		return string(line[:j])
	}
	return "a file"
}

// baseContent is path's content at the base commit, or nothing if it
// didn't exist there.
func (w *workspace) baseContent(ctx context.Context, path string) ([]byte, error) {
	if strings.ContainsAny(path, "\n\r") {
		return nil, nil // can't be asked for on cat-file's input; counts as new
	}
	out, err := w.git(ctx, []byte(w.baseSHA+":"+path+"\n"), "cat-file", "--batch")
	if err != nil {
		return nil, fmt.Errorf("couldn't read %s at the base commit: %w", path, err)
	}
	// <sha> blob <size>\n<content>\n, or <object> missing\n
	nl := bytes.IndexByte(out, '\n')
	if nl < 0 {
		return nil, nil
	}
	header := strings.Fields(string(out[:nl]))
	if len(header) != 3 || header[1] != "blob" {
		return nil, nil
	}
	n, err := strconv.Atoi(header[2])
	if err != nil || len(out) < nl+1+n {
		return nil, fmt.Errorf("couldn't read %s at the base commit", path)
	}
	return out[nl+1 : nl+1+n], nil
}
