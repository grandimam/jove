// Package naming validates and parses the names that appear in jove URLs
// (jove.run/<owner>/<project>/<number>) and CLI addresses (<owner>/<project>#42).
//
// Users and groups share one namespace of handles, so jove.run/<handle> always
// resolves to exactly one thing.
package naming

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	MaxHandleLen  = 39
	MaxProjectLen = 100
	MaxTagLen     = 30
)

var (
	// Letters and digits, with single hyphens between them.
	handleRE = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9]|-[a-z0-9])*$`)
	// Letters, digits, '.', '_' and '-', starting and ending with a letter or digit.
	projectRE = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9._-]*[a-z0-9])?$`)
	tagRE     = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$`)
)

// Handles that would collide with top-level pages on jove.run.
var reservedHandles = set(
	"about", "activate", "admin", "api", "app", "assets", "auth", "blog",
	"dashboard", "docs", "explore", "group", "groups", "help", "install",
	"invite", "jove", "login", "logout", "me", "new", "pricing", "privacy", "project",
	"projects", "root", "run", "runner", "runners", "security", "settings", "setup",
	"signup", "static", "status", "support", "system", "task", "tasks",
	"terms", "user", "users", "www",
)

// Project names that would collide with pages under jove.run/<owner>/.
var reservedProjects = set(
	"members", "new", "projects", "runners", "settings", "subgroups", "tasks",
)

func ValidateHandle(h string) error {
	switch {
	case h == "":
		return fmt.Errorf("handle is required")
	case len(h) > MaxHandleLen:
		return fmt.Errorf("handle %q is longer than %d characters", h, MaxHandleLen)
	case h != strings.ToLower(h):
		return fmt.Errorf("handle %q must be lowercase", h)
	case !handleRE.MatchString(h):
		return fmt.Errorf("handle %q may contain only a-z, 0-9 and single hyphens, and cannot start or end with a hyphen", h)
	case reservedHandles[h]:
		return fmt.Errorf("handle %q is reserved", h)
	}
	return nil
}

func ValidateProjectName(name string) error {
	switch {
	case name == "":
		return fmt.Errorf("project name is required")
	case len(name) > MaxProjectLen:
		return fmt.Errorf("project name %q is longer than %d characters", name, MaxProjectLen)
	case name != strings.ToLower(name):
		return fmt.Errorf("project name %q must be lowercase", name)
	case !projectRE.MatchString(name):
		return fmt.Errorf("project name %q may contain only a-z, 0-9, '.', '_' and '-', and must start and end with a letter or digit", name)
	case reservedProjects[name]:
		return fmt.Errorf("project name %q is reserved", name)
	}
	return nil
}

func ValidateTag(tag string) error {
	if len(tag) > MaxTagLen || !tagRE.MatchString(tag) {
		return fmt.Errorf("tag %q must be 1-%d characters of a-z, 0-9 and '-'", tag, MaxTagLen)
	}
	return nil
}

// ParseProject splits "owner/project".
func ParseProject(ref string) (owner, project string, err error) {
	owner, project, ok := strings.Cut(ref, "/")
	if !ok || owner == "" || project == "" || strings.Contains(project, "/") {
		return "", "", fmt.Errorf("project %q should look like owner/project", ref)
	}
	return owner, project, nil
}

// ParseTask splits "owner/project#42".
func ParseTask(ref string) (owner, project string, number int64, err error) {
	proj, num, ok := strings.Cut(ref, "#")
	if !ok {
		return "", "", 0, fmt.Errorf("task %q should look like owner/project#42", ref)
	}
	owner, project, err = ParseProject(proj)
	if err != nil {
		return "", "", 0, fmt.Errorf("task %q should look like owner/project#42", ref)
	}
	number, err = ParseTaskNumber(num)
	return owner, project, number, err
}

// ParseTaskNumber accepts "42" or "#42".
func ParseTaskNumber(s string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimPrefix(s, "#"), 10, 64)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%q is not a task number", s)
	}
	return n, nil
}

func set(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, it := range items {
		m[it] = true
	}
	return m
}
