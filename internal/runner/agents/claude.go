package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Claude runs Claude Code (`claude`) in print mode, reading its stream-json
// events.
//
// By default it runs with --restricted: Claude Code reads and edits files in
// the clone only, has no shell or other code-running tools and no web fetch,
// ignores the repository's and your own settings files (so a repository's
// hooks never run), and loads no MCP servers. Edits are accepted without
// asking; anything else that would need permission is refused.
//
// With Trust, it runs with --dangerously-skip-permissions instead: Claude
// Code may run any shell command as you, anywhere on this machine.
//
// In the task's sandbox (Job.Box) it runs with --permission-mode
// bypassPermissions whatever Trust says, since the sandbox is the boundary.
// Its login comes from CLAUDE_CODE_OAUTH_TOKEN (or ANTHROPIC_API_KEY) in the
// runner's environment, passed on and never stored; without one, from the
// macOS Keychain, read-only, or on Linux from a copy of
// ~/.claude/.credentials.json.
type Claude struct {
	Trust bool
	Bin   string // defaults to "claude"
}

func (c *Claude) Name() string    { return "claude" }
func (c *Claude) NeedsRepo() bool { return true }

// Mode says what Claude Code may do, for the person starting the runner.
func (c *Claude) Mode() string {
	if c.Trust {
		return "may run any command as you, anywhere on this machine"
	}
	return "may read and edit files in the task's clone; no shell commands, web fetch or MCP servers"
}

// Check makes sure Claude Code is installed.
func (c *Claude) Check() error { return lookPath(c.Name(), c.bin()) }

func (c *Claude) bin() string {
	if c.Bin != "" {
		return c.Bin
	}
	return "claude"
}

func (c *Claude) args() []string {
	args := []string{"--print", "--output-format", "stream-json", "--verbose", "--strict-mcp-config"}
	if c.Trust {
		return append(args, "--dangerously-skip-permissions")
	}
	return append(args, "--restricted", "--permission-mode", "acceptEdits", "--permission-prompts", "none")
}

// sandboxArgs is the command line in the sandbox, which is the boundary, so
// Claude Code's own permission checks are off. Its own sandbox can't nest in
// ours, and stays off.
func (c *Claude) sandboxArgs() []string {
	return []string{"--print", "--output-format", "stream-json", "--verbose", "--strict-mcp-config",
		"--permission-mode", "bypassPermissions", "--no-session-persistence"}
}

// claudeHosts are Claude Code's API and its login refresh.
var claudeHosts = []string{"api.anthropic.com", "platform.claude.com"}

// sandboxSetup prepares a sandboxed run. CLAUDE_CONFIG_DIR stays unset:
// Claude Code names its Keychain item after it, so changing it would lose
// the login. The scratch home means your settings, hooks, MCP servers and
// CLAUDE.md aren't loaded and can't be changed.
func (c *Claude) sandboxSetup(box *Box) (*setup, error) {
	// Claude Code keeps its temporary files in /tmp/claude-<uid> whatever
	// TMPDIR says. On macOS the sandbox hides /tmp, and once the member has
	// run claude there, that directory exists: mkdir fails with EEXIST and
	// the sandbox refuses the stat that would show it's a directory. So it
	// gets a private one in the scratch home instead.
	tmp := filepath.Join(box.Home, "tmp")
	if err := os.Mkdir(tmp, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("couldn't create claude's temporary directory in the sandbox: %w", err)
	}
	st := &setup{
		args:  c.sandboxArgs(),
		env:   []string{"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_TMPDIR=" + tmp},
		hosts: claudeHosts,
		roots: []string{filepath.Join(box.userHome(), ".local", "share", "claude")}, // the native installer
	}
	var passed []string
	for _, key := range []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY"} {
		if v := box.getenv(key); v != "" {
			st.env = append(st.env, key+"="+v)
			box.secret(v)
			passed = append(passed, key)
		}
	}
	if len(passed) > 0 {
		st.notes = append(st.notes, "signed in with "+strings.Join(passed, " and ")+" from the runner's environment")
		return st, nil
	}

	if box.os() == "darwin" {
		// The Keychain, read-only: writing would need ~/Library/Keychains
		// writable, which would let a task delete it.
		if err := linkKeychains(box); err != nil {
			return nil, fmt.Errorf("couldn't make claude's Keychain login reachable in the sandbox: %w", err)
		}
		st.keychain = true
		st.notes = append(st.notes, "using claude's login from your Keychain, read-only (for public groups, `claude setup-token` and CLAUDE_CODE_OAUTH_TOKEN are safer)")
		st.after = func(log io.Writer) {
			// A refreshed login can't be saved to the Keychain from the
			// sandbox, so Claude Code falls back to a file in the scratch
			// home, which goes with the task. jove doesn't write it to the
			// Keychain: nothing in it shows it's still your account.
			creds := filepath.Join(box.Home, ".claude", ".credentials.json")
			b, err := readInside(creds, box.Home)
			if err != nil {
				return
			}
			for _, s := range loginStrings(b) {
				box.secret(s)
			}
			os.Remove(creds)
			say(log, "claude refreshed its login during the task and couldn't save it to your Keychain from the sandbox. If claude asks you to sign in again, run `claude` once; `claude setup-token` and CLAUDE_CODE_OAUTH_TOKEN avoid this")
		}
		return st, nil
	}

	real := filepath.Join(box.userHome(), ".claude", ".credentials.json")
	l, err := copyLoginIn(c.Name(), box, real, filepath.Join(box.Home, ".claude", ".credentials.json"),
		sameLoginExcept("accessToken", "refreshToken", "expiresAt"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("claude's login isn't in %s, so the sandbox can't use it. Run `claude setup-token` and start the runner with CLAUDE_CODE_OAUTH_TOKEN set", real)
	}
	if err != nil {
		return nil, err
	}
	st.logins = append(st.logins, l)
	return st, nil
}

func (c *Claude) Run(ctx context.Context, job Job, log io.Writer) (Result, error) {
	log = syncLog(log)
	p := &claudeParser{log: log}
	cmd := command{
		agent: c.Name(),
		bin:   c.bin(),
		args:  c.args(),
		dir:   job.Dir,
		unset: []string{"CLAUDECODE"}, // set inside a Claude Code session; it would refuse to start
		stdin: job.Prompt,
	}
	if job.Box != nil {
		cmd.box = job.Box
		cmd.prepare = func() (*setup, error) { return c.sandboxSetup(job.Box) }
	}
	tail, err := cmd.run(ctx, log, p.line)
	if ctx.Err() != nil {
		return Result{}, err
	}
	if err != nil || p.failed {
		return Result{}, failure(c.Name(), err, p.reported, tail)
	}
	if !p.done {
		return Result{}, fmt.Errorf("claude stopped before finishing the task, without an error (%s)", orNone(tail))
	}
	return Result{Summary: p.summary()}, nil
}

// claudeEvent is one line of `claude --print --output-format stream-json`.
type claudeEvent struct {
	Type    string `json:"type"` // system, assistant, user, result
	Subtype string `json:"subtype"`
	Model   string `json:"model"`
	Message struct {
		Content []struct {
			Type    string          `json:"type"` // text, tool_use, tool_result, thinking
			Text    string          `json:"text"`
			Name    string          `json:"name"`
			Input   json.RawMessage `json:"input"`
			Content json.RawMessage `json:"content"`
			IsError bool            `json:"is_error"`
		} `json:"content"`
	} `json:"message"`
	Result   string          `json:"result"`
	IsError  bool            `json:"is_error"`
	Errors   json.RawMessage `json:"errors"`
	NumTurns int             `json:"num_turns"`
	CostUSD  float64         `json:"total_cost_usd"`
}

type claudeParser struct {
	log      io.Writer
	lastText string // the latest thing Claude said
	result   string // the final result, when it finished
	done     bool
	failed   bool
	reported string // the error Claude gave, if any
}

func (p *claudeParser) line(b []byte) {
	var e claudeEvent
	if json.Unmarshal(b, &e) != nil {
		sayText(p.log, string(b))
		return
	}
	switch e.Type {
	case "system":
		if e.Subtype == "init" && e.Model != "" {
			say(p.log, "started · model %s", e.Model)
		}
	case "assistant":
		for _, c := range e.Message.Content {
			switch c.Type {
			case "text":
				if strings.TrimSpace(c.Text) != "" {
					sayText(p.log, c.Text)
					p.lastText = c.Text
				}
			case "tool_use":
				if t := toolTarget(c.Input); t != "" {
					say(p.log, "→ %s %s", c.Name, t)
				} else {
					say(p.log, "→ %s", c.Name)
				}
			}
		}
	case "user":
		for _, c := range e.Message.Content {
			if c.Type == "tool_result" && c.IsError {
				say(p.log, "  ✗ %s", short(firstLine(toolResultText(c.Content)), 160))
			}
		}
	case "result":
		p.done = true
		p.result = e.Result
		if e.IsError || (e.Subtype != "" && e.Subtype != "success") {
			p.failed = true
			p.reported = messageOf(e.Errors)
			if p.reported == "" {
				p.reported = strings.TrimSpace(e.Result)
			}
			if p.reported == "" {
				p.reported = strings.ReplaceAll(e.Subtype, "_", " ")
			}
			return
		}
		say(p.log, "finished · %d turn(s) · $%.2f", e.NumTurns, e.CostUSD)
	}
}

func (p *claudeParser) summary() string {
	if s := strings.TrimSpace(p.result); s != "" {
		return s
	}
	return strings.TrimSpace(p.lastText)
}

// toolResultText is a tool result's content, which is either a string or a
// list of content blocks.
func toolResultText(v json.RawMessage) string {
	var s string
	if json.Unmarshal(v, &s) == nil {
		return s
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(v, &blocks)
	var parts []string
	for _, b := range blocks {
		parts = append(parts, b.Text)
	}
	return strings.Join(parts, "\n")
}

func orNone(s string) string {
	if s == "" {
		return "it printed nothing to standard error"
	}
	return s
}
