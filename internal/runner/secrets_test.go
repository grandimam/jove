package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jove.run/jove/internal/api"
)

// Made-up credentials in the shapes real ones have.
var (
	fakeGitHub    = "ghp_" + strings.Repeat("aB3d", 9)
	fakeAnthropic = "sk-ant-api03-" + strings.Repeat("Xy7_", 8)
	fakeOpenAI    = "sk-proj-" + strings.Repeat("Q9w-E", 6)
	fakeAWS       = "AKIA" + "ZQ3XKJ7PLM2RT8VB"
	fakeJove      = "jr_" + strings.Repeat("Zk9-", 11)
)

func TestFindCredentials(t *testing.T) {
	for text, want := range map[string]string{
		"token = " + fakeGitHub:                                 "a GitHub token",
		"gho_" + strings.Repeat("x1Y", 12):                      "a GitHub token",
		"ghs_" + strings.Repeat("x1Y", 12):                      "a GitHub token",
		"ghu_" + strings.Repeat("x1Y", 12):                      "a GitHub token",
		"github_pat_11ABCDEFG0123456789_abcdefghijklmnopqrstuv": "a GitHub token",
		"ANTHROPIC_API_KEY=" + fakeAnthropic:                    "an Anthropic key or token",
		`"key": "` + fakeOpenAI + `"`:                           "an OpenAI key",
		"aws_access_key_id = " + fakeAWS:                        "an AWS access key",
		"-----BEGIN OPENSSH PRIVATE KEY-----\nb3Blbn":           "a private key",
		"-----BEGIN RSA PRIVATE KEY-----":                       "a private key",
		"-----BEGIN PRIVATE KEY-----":                           "a private key",
		"JOVE_TOKEN=" + fakeJove:                                "a jove token",
	} {
		got := findCredentials([]byte(text))
		if len(got) == 0 || got[0].what != want {
			t.Errorf("%q: found %+v, want %s", text, got, want)
		}
	}
	for _, text := range []string{
		"sk-spinner-double-bounce-container", // a stylesheet, not a key
		"AKIAIOSFODNN7EXAMPLE",               // AWS's published example
		"ghp_short",
		"task-" + strings.Repeat("Ab1", 10), // not at a word boundary
		"-----BEGIN PUBLIC KEY-----",
		"js_this_is_a_very_long_snake_case_identifier_name_here",
	} {
		if got := findCredentials([]byte(text)); len(got) != 0 {
			t.Errorf("%q: found %+v, want nothing", text, got)
		}
	}
}

func TestRedact(t *testing.T) {
	s := &secretSet{}
	s.add("login-string-0123456789", "the agent's login")
	s.add("short", "ignored: too short to look for")
	got := s.redact("a login-string-0123456789 and a " + fakeGitHub + ", short")
	if got != "a [redacted] and a [redacted], short" {
		t.Errorf("redact = %q", got)
	}
}

// collectFor runs collect on a clone that do changed, with a credential-like
// fixture already in the repository.
func collectFor(t *testing.T, do func(dir string)) (*workspace, api.CompleteRequest) {
	t.Helper()
	files := map[string]file{"fixtures/keys.txt": {content: "example: " + fakeAWS + "\n"}}
	for k, v := range startFiles {
		files[k] = v
	}
	ws, _ := cloneForTest(t, files)
	do(ws.dir)
	got, err := ws.collect(context.Background(), defaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	return ws, api.CompleteRequest{Summary: "Did the task.", Changes: got.changes}
}

func TestSecretsAreNotSent(t *testing.T) {
	ctx := context.Background()
	login := &secretSet{}
	login.add("the-agents-own-login-0123456789", "the agent's login")

	// What was already in the repository may stay, even in a changed file.
	ws, req := collectFor(t, func(dir string) {
		writeFile(t, filepath.Join(dir, "fixtures", "keys.txt"), "example: "+fakeAWS+"\nmore: text\n", false)
		edit(t, dir)
	})
	if err := checkSecrets(ctx, ws, req, login); err != nil {
		t.Errorf("a credential already in the repository: %v", err)
	}

	for name, tc := range map[string]struct {
		do      func(dir string)
		summary string
		want    string
	}{
		"a new token": {
			do: func(dir string) {
				writeFile(t, filepath.Join(dir, "src", "config.go"), "const token = \""+fakeGitHub+"\"\n", false)
			},
			want: "src/config.go contains a GitHub token",
		},
		"the login": {
			do: func(dir string) {
				writeFile(t, filepath.Join(dir, "notes.md"), "the-agents-own-login-0123456789\n", false)
			},
			want: "notes.md contains the agent's login",
		},
		"a private key": {
			do: func(dir string) {
				writeFile(t, filepath.Join(dir, "id"), "-----BEGIN OPENSSH PRIVATE KEY-----\nAAAA\n", false)
			},
			want: "id contains a private key",
		},
		"a new key in the fixture": {
			do: func(dir string) {
				writeFile(t, filepath.Join(dir, "fixtures", "keys.txt"), "example: "+fakeAWS+"\nreal: "+fakeOpenAI+"\n", false)
			},
			want: "fixtures/keys.txt contains an OpenAI key",
		},
		"the login in the summary": {
			do:      func(string) {},
			summary: "Done. By the way: the-agents-own-login-0123456789",
			want:    "the agent's summary contains the agent's login",
		},
		"a key in the summary": {
			do:      func(string) {},
			summary: "Here's a key: " + fakeAnthropic,
			want:    "the agent's summary contains an Anthropic key or token",
		},
	} {
		ws, req := collectFor(t, tc.do)
		if tc.summary != "" {
			req.Summary = tc.summary
		}
		err := checkSecrets(ctx, ws, req, login)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
			continue
		}
		for _, s := range []string{"the-agents-own-login", fakeGitHub, fakeOpenAI, fakeAnthropic, "AAAA"} {
			if strings.Contains(err.Error(), s) {
				t.Errorf("%s: the error shows the secret: %v", name, err)
			}
		}
	}

	// The diff on its own, as the server would show it for review.
	ws, req = collectFor(t, func(string) {})
	req.Changes.Diff = "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-old\n+" + fakeAnthropic + "\n"
	if err := checkSecrets(ctx, ws, req, login); err == nil || !strings.Contains(err.Error(), "the diff of a.txt contains an Anthropic key") {
		t.Errorf("diff: %v", err)
	}
	req.Changes.Diff = "diff --git a/b.txt b/b.txt\n+the-agents-own-login-0123456789\n"
	if err := checkSecrets(ctx, ws, req, login); err == nil || !strings.Contains(err.Error(), "the diff of b.txt contains the agent's login") {
		t.Errorf("diff with the login: %v", err)
	}
	// A line the change removes isn't sent as new.
	req.Changes.Diff = "diff --git a/c.txt b/c.txt\n-" + fakeAnthropic + "\n"
	if err := checkSecrets(ctx, ws, req, login); err != nil {
		t.Errorf("a removed line: %v", err)
	}
}

func TestBaseContent(t *testing.T) {
	ws, _ := cloneForTest(t, startFiles)
	os.WriteFile(filepath.Join(ws.dir, "README.md"), []byte("changed\n"), 0o644)
	got, err := ws.baseContent(context.Background(), "README.md")
	if err != nil || string(got) != "hello\n" {
		t.Errorf("README.md at the base = %q, %v", got, err)
	}
	got, err = ws.baseContent(context.Background(), "new.txt")
	if err != nil || got != nil {
		t.Errorf("a new file at the base = %q, %v", got, err)
	}
}
