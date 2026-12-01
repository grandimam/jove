package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// These tests check how a Spec turns into a Seatbelt profile. They run on every system and start no sandbox.

func TestNewPlanRejectsBadSpecs(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}
	dir := t.TempDir()
	tests := map[string]Spec{
		"no command":          {Dir: dir},
		"no dir":              {Command: []string{"true"}},
		"relative dir":        {Dir: "clone", Command: []string{"true"}},
		"missing dir":         {Dir: filepath.Join(dir, "missing"), Command: []string{"true"}},
		"home as dir":         {Dir: home, Command: []string{"true"}},
		"root as dir":         {Dir: "/", Command: []string{"true"}},
		"home writable":       {Dir: dir, Command: []string{"true"}, WritablePaths: []string{home}},
		"relative read path":  {Dir: dir, Command: []string{"true"}, ReadOnlyPaths: []string{".ssh"}},
		"hidden dir writable": {Dir: dir, Command: []string{"true"}, HiddenPaths: []string{filepath.Join(dir, "x")}},
		"bad allowed host":    {Dir: dir, Command: []string{"true"}, AllowHosts: []string{"https://example.com"}},
	}
	for name, spec := range tests {
		if _, err := newPlan(spec); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestNewPlanResolvesSymlinksAndKeepsTheLink(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "versions", "2.1")
	link := filepath.Join(root, "bin", "agent")
	os.MkdirAll(filepath.Dir(real), 0o755)
	os.MkdirAll(filepath.Dir(link), 0o755)
	os.WriteFile(real, []byte("#!/bin/sh\n"), 0o755)
	os.Symlink(real, link)

	p, err := newPlan(Spec{Dir: root, Command: []string{"agent"}, ReadOnlyPaths: []string{link}})
	if err != nil {
		t.Fatal(err)
	}
	realReal, _ := filepath.EvalSymlinks(real)
	if !slices.Contains(p.read, realReal) || !slices.Contains(p.read, link) {
		t.Errorf("read paths %q should hold both %q and the link %q", p.read, realReal, link)
	}
}

func TestNewPlanDropsManagedVariables(t *testing.T) {
	p, err := newPlan(Spec{Dir: t.TempDir(), Command: []string{"true"},
		Env: []string{"PATH=/bin", "HTTPS_PROXY=http://elsewhere", "no_proxy=*", "TMPDIR=/tmp"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.env, []string{"PATH=/bin"}) {
		t.Errorf("env = %q, want only PATH", p.env)
	}
}

func testPlan(t *testing.T) *plan {
	t.Helper()
	return &plan{
		dir:       "/work/clone",
		command:   []string{"agent", "--flag"},
		hidden:    []string{"/home/me", "/tmp"},
		read:      []string{"/home/me/.agent/bin"},
		write:     []string{"/work/clone", "/home/me/.agent/state.json"},
		protected: []string{"/work/clone/.git/hooks"},
	}
}

func TestSeatbeltProfileKeepsPathsOutOfTheText(t *testing.T) {
	p := testPlan(t)
	evil := `/work/x") (allow default) ("`
	p.read = append(p.read, evil)
	profile, params := seatbeltProfile(p, seatbeltOptions{proxyPort: 4321})
	if strings.Contains(profile, "(allow default)") || strings.Contains(profile, "/work") {
		t.Errorf("a path leaked into the profile text:\n%s", profile)
	}
	if !slices.ContainsFunc(params, func(kv string) bool { return strings.HasSuffix(kv, "="+evil) }) {
		t.Errorf("the path should be passed as a parameter; params = %q", params)
	}
	for _, want := range []string{
		"(deny default)",
		`(allow network-outbound (remote ip "localhost:4321"))`,
		`(deny file-write*`,
	} {
		if !strings.Contains(profile, want) {
			t.Errorf("profile lacks %s", want)
		}
	}
	if strings.Contains(profile, "SecurityServer") {
		t.Error("the keychain is reachable without AllowKeychain")
	}
	// Protected paths must come after the rules that make things writable,
	// since Seatbelt applies the last matching rule.
	if strings.Index(profile, "(deny file-write*") < strings.Index(profile, "(allow file-write*") {
		t.Error("protected paths come before writable ones and would be overridden")
	}
	// Reopened paths must come after the hidden ones, for the same reason.
	if strings.Index(profile, "(allow file-read*\n") < strings.Index(profile, "(deny file-read*") {
		t.Error("reopened paths come before hidden ones and would be overridden")
	}
}

func TestSeatbeltProfileProtectsParentsOfProtectedPaths(t *testing.T) {
	got := protectedParents([]string{"/work/clone/.git/hooks"}, []string{"/work/clone"})
	want := []string{"/work/clone/.git", "/work/clone"}
	if !slices.Equal(got, want) {
		t.Errorf("protectedParents = %q, want %q", got, want)
	}
}

func TestSeatbeltProfileWithoutNetwork(t *testing.T) {
	profile, _ := seatbeltProfile(testPlan(t), seatbeltOptions{})
	if strings.Contains(profile, "remote ip") || strings.Contains(profile, "trustd") {
		t.Errorf("a profile without network allows some:\n%s", profile)
	}
}
