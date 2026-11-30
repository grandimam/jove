package naming

import (
	"strings"
	"testing"
)

func TestValidateHandle(t *testing.T) {
	ok := []string{"a", "aisha", "weekend-hackers", "b2b", "x-1-y", strings.Repeat("a", 39)}
	for _, h := range ok {
		if err := ValidateHandle(h); err != nil {
			t.Errorf("ValidateHandle(%q) = %v, want ok", h, err)
		}
	}
	bad := []string{"", "Aisha", "-lead", "trail-", "dou--ble", "under_score", "dot.ted", "spa ce", "émile", strings.Repeat("a", 40), "admin", "settings"}
	for _, h := range bad {
		if err := ValidateHandle(h); err == nil {
			t.Errorf("ValidateHandle(%q) = nil, want error", h)
		}
	}
}

func TestValidateProjectName(t *testing.T) {
	ok := []string{"recipe-app", "parser", "docs.site", "my_repo", "a", "v2"}
	for _, n := range ok {
		if err := ValidateProjectName(n); err != nil {
			t.Errorf("ValidateProjectName(%q) = %v, want ok", n, err)
		}
	}
	bad := []string{"", "Recipe", ".hidden", "trail-", "a/b", "settings", "new", strings.Repeat("a", 101)}
	for _, n := range bad {
		if err := ValidateProjectName(n); err == nil {
			t.Errorf("ValidateProjectName(%q) = nil, want error", n)
		}
	}
}

func TestParseTask(t *testing.T) {
	owner, project, n, err := ParseTask("weekend-hackers/recipe-app#42")
	if err != nil || owner != "weekend-hackers" || project != "recipe-app" || n != 42 {
		t.Fatalf("ParseTask = %q %q %d %v", owner, project, n, err)
	}
	for _, bad := range []string{"recipe-app#1", "a/b", "a/b#", "a/b#0", "a/b#x", "/b#1", "a/b/c#1"} {
		if _, _, _, err := ParseTask(bad); err == nil {
			t.Errorf("ParseTask(%q) = nil error, want error", bad)
		}
	}
}

func TestParseTaskNumber(t *testing.T) {
	for in, want := range map[string]int64{"7": 7, "#7": 7} {
		if n, err := ParseTaskNumber(in); err != nil || n != want {
			t.Errorf("ParseTaskNumber(%q) = %d, %v", in, n, err)
		}
	}
	for _, bad := range []string{"", "#", "-1", "0", "1.5"} {
		if _, err := ParseTaskNumber(bad); err == nil {
			t.Errorf("ParseTaskNumber(%q) = nil error", bad)
		}
	}
}
