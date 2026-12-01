package runner

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// The oldest git that understands GIT_CONFIG_COUNT (2.31) and
// GIT_CONFIG_GLOBAL (2.32), which keep the repository token off the command
// line and your own git settings out of the runner's way.
const minGitMajor, minGitMinor = 2, 32

var gitVersionRE = regexp.MustCompile(`(\d+)\.(\d+)`)

// CheckGit makes sure git is installed and new enough to clone repositories
// for the runner.
func CheckGit() error {
	path, err := exec.LookPath("git")
	if err != nil {
		return fmt.Errorf("git isn't installed (or isn't on your PATH), and the runner needs it to clone repositories. Install git %d.%d or newer and start the runner again", minGitMajor, minGitMinor)
	}
	out, err := exec.Command(path, "version").Output()
	if err != nil {
		return fmt.Errorf("couldn't run `git version` (%v); check that git works on this machine", err)
	}
	version := strings.TrimSpace(string(out))
	m := gitVersionRE.FindStringSubmatch(version)
	if m == nil {
		return nil // an unusual build; let it try
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	if major < minGitMajor || (major == minGitMajor && minor < minGitMinor) {
		return fmt.Errorf("the runner needs git %d.%d or newer, and this machine has %s. Update git and start the runner again", minGitMajor, minGitMinor, version)
	}
	return nil
}

// gitConfig is set for every git command the runner runs, ahead of anything
// in the repository. It keeps git from asking for, or offering, your own
// credentials, and from running a file-system monitor or hooks (such as
// post-index-change, which `git add` runs) that an agent left in the clone.
var gitConfig = [][2]string{
	{"credential.helper", ""}, // the empty value clears every helper
	{"core.fsmonitor", "false"},
	{"core.hooksPath", os.DevNull},
}

// git runs a git command for the runner and returns its standard output.
// It runs isolated from your git settings and from git variables in the
// environment, so the clone and the changes jove reads from it don't depend
// on how this machine is set up. extraConfig is added to gitConfig.
func git(ctx context.Context, dir string, env []string, extraConfig [][2]string, stdin io.Reader, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(gitEnv(append(append([][2]string{}, gitConfig...), extraConfig...)), env...)
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, CheckGit()
		}
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, &gitError{cmd: args[0], msg: msg}
	}
	return stdout.Bytes(), nil
}

type gitError struct {
	cmd string // the git subcommand
	msg string // what git said
}

func (e *gitError) Error() string { return fmt.Sprintf("git %s: %s", e.cmd, e.msg) }

// gitEnv is the environment for the runner's git commands: this process's,
// minus every GIT_ variable, jove's own variables and askpass helpers, plus
// config passed through GIT_CONFIG_COUNT so it never appears on a command
// line or in .git/config.
func gitEnv(config [][2]string) []string {
	var env []string
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(key, "GIT_") || strings.HasPrefix(key, "JOVE_") || key == "SSH_ASKPASS" {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_LITERAL_PATHSPECS=1",
		"GIT_ALLOW_PROTOCOL=https:http:file",
		"GIT_CONFIG_COUNT="+strconv.Itoa(len(config)),
	)
	for i, kv := range config {
		env = append(env,
			"GIT_CONFIG_KEY_"+strconv.Itoa(i)+"="+kv[0],
			"GIT_CONFIG_VALUE_"+strconv.Itoa(i)+"="+kv[1],
		)
	}
	return env
}

// authConfig makes git send token to GitHub the way GitHub expects an
// installation token: as the password of the user x-access-token.
func authConfig(token string) [][2]string {
	if token == "" {
		return nil
	}
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	return [][2]string{{"http.extraHeader", "Authorization: Basic " + basic}}
}

// redact removes secret from s, in case a message ever echoes it.
func redact(s, secret string) string {
	if secret == "" {
		return s
	}
	s = strings.ReplaceAll(s, secret, "***")
	return strings.ReplaceAll(s, base64.StdEncoding.EncodeToString([]byte("x-access-token:"+secret)), "***")
}
