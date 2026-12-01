package cli

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestManagingMembers(t *testing.T) {
	ctx := context.Background()
	c := newCLI(t)
	c.ok("group", "create", "weekend")

	out := c.ok("group", "invite", "weekend", "--role", "contributor", "--expires", "2d", "--uses", "3")
	contains(t, out, "✓ invite to weekend as a contributor", "3 uses", c.url+"/invite/ji_", "won't be shown again")
	code := regexp.MustCompile(`/invite/(ji_[A-Za-z0-9_-]+)`).FindStringSubmatch(out)
	if code == nil {
		t.Fatalf("no link in:\n%s", out)
	}

	ben, err := c.store.EnsureUser(ctx, "ben")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.store.AcceptInvite(ctx, ben, code[1]); err != nil {
		t.Fatal(err)
	}
	out = c.ok("group", "members", "weekend")
	contains(t, out, "HANDLE", "dev", "owner (primary)", "ben", "contributor")

	contains(t, c.ok("group", "role", "weekend", "ben", "maintainer"), "✓ ben is now a maintainer of weekend")
	contains(t, c.ok("group", "members", "weekend"), "maintainer")
	contains(t, c.ok("group", "remove", "weekend", "ben"), "✓ removed ben from weekend")
	if out := c.ok("group", "members", "weekend"); strings.Contains(out, "ben") {
		t.Fatalf("ben is still listed:\n%s", out)
	}
	contains(t, c.ok("--json", "group", "members", "weekend"), `"handle": "dev"`, `"role": "owner"`)

	for _, args := range [][]string{
		{"group", "invite", "weekend", "--expires", "soon"},
		{"group", "invite", "weekend", "--expires", "40d"},
		{"group", "invite", "weekend", "--role", "owner"},
		{"group", "role", "weekend", "dev", "member"},
		{"group", "remove", "weekend", "dev"},
		{"group", "remove", "weekend", "nobody"},
	} {
		if _, err := c.run(args...); err == nil {
			t.Errorf("jove %s succeeded", strings.Join(args, " "))
		}
	}
	if _, err := c.run("group", "role", "weekend", "dev", "member"); err == nil || !strings.Contains(err.Error(), "primary owner") {
		t.Errorf("demoting the primary owner: %v", err)
	}
}

func TestParseExpiry(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"7d": 7 * 24 * time.Hour, "2w": 14 * 24 * time.Hour, "12h": 12 * time.Hour, "90m": 90 * time.Minute, "1.5d": 36 * time.Hour,
	} {
		if got, err := parseExpiry(in); err != nil || got != want {
			t.Errorf("parseExpiry(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "d", "-1d", "0h", "soon", "7 days"} {
		if _, err := parseExpiry(in); err == nil {
			t.Errorf("parseExpiry(%q) succeeded", in)
		}
	}
}
