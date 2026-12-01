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

// Codex runs OpenAI's Codex CLI (`codex exec`), reading its JSONL events.
//
// Codex can't be told to edit files without a shell: it always has one, and
// its sandbox decides what the shell may do. By default it runs with
// --sandbox workspace-write and network access off: it edits files in the
// clone and runs commands that can write only inside the clone (and temporary
// directories) and can't reach the network. Commands can still read files
// elsewhere on this machine. It never stops to ask for approval.
//
// With Trust, it runs with --sandbox danger-full-access: commands run as you,
// with no sandbox and with network access.
//
// In the task's sandbox (Job.Box) it runs with
// --dangerously-bypass-approvals-and-sandbox whatever Trust says: Codex's
// own Seatbelt sandbox can't nest in jove's, and jove's is the boundary.
// It gets a copy of its login (auth.json) in a scratch CODEX_HOME; a
// refreshed login is copied back only if it's still the same account.
type Codex struct {
	Trust bool
	Bin   string // defaults to "codex"
}

func (c *Codex) Name() string    { return "codex" }
func (c *Codex) NeedsRepo() bool { return true }

// Mode says what Codex may do, for the person starting the runner.
func (c *Codex) Mode() string {
	if c.Trust {
		return "may run any command as you, with no sandbox and with network access"
	}
	return "may edit files in the task's clone and run sandboxed commands that can't write outside it or use the network"
}

// Check makes sure Codex is installed.
func (c *Codex) Check() error { return lookPath(c.Name(), c.bin()) }

func (c *Codex) bin() string {
	if c.Bin != "" {
		return c.Bin
	}
	return "codex"
}

// args builds the command line. The prompt comes on standard input ("-");
// Codex writes its final message to lastMessage.
func (c *Codex) args(dir, lastMessage string) []string {
	args := []string{"exec", "--json", "--cd", dir, "--output-last-message", lastMessage, "-c", `approval_policy="never"`}
	if c.Trust {
		args = append(args, "--sandbox", "danger-full-access")
	} else {
		args = append(args, "--sandbox", "workspace-write", "-c", "sandbox_workspace_write.network_access=false")
	}
	return append(args, "-")
}

// sandboxArgs is the command line in the sandbox. The prompt comes on
// standard input ("-"); nothing of the session is kept (--ephemeral).
func (c *Codex) sandboxArgs(dir, lastMessage string) []string {
	return []string{"exec", "--dangerously-bypass-approvals-and-sandbox", "--ephemeral", "--json", "--color", "never",
		"--cd", dir, "--output-last-message", lastMessage, "-"}
}

// codexHosts: chatgpt.com is the API for ChatGPT sign-in, auth.openai.com
// refreshes it, and api.openai.com is for API keys.
var codexHosts = []string{"chatgpt.com", "auth.openai.com", "api.openai.com"}

// sandboxSetup prepares a sandboxed run, with the login copied into a
// scratch CODEX_HOME. Pointing CODEX_HOME at your own ~/.codex instead
// would need it writable, which would let a task rewrite config.toml.
func (c *Codex) sandboxSetup(job Job, lastMessage string) (*setup, error) {
	box := job.Box
	codexHome := filepath.Join(box.Home, ".codex")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		return nil, err
	}
	st := &setup{
		args:  c.sandboxArgs(job.Dir, lastMessage),
		env:   []string{"CODEX_HOME=" + codexHome},
		hosts: codexHosts,
		roots: []string{filepath.Join(box.userHome(), ".codex", "packages")}, // the standalone installer
	}
	real := codexAuthPath(box)
	l, err := copyLoginIn(c.Name(), box, real, filepath.Join(codexHome, "auth.json"), checkCodexLogin)
	switch {
	case err == nil:
		st.logins = append(st.logins, l)
	case errors.Is(err, fs.ErrNotExist) && box.os() == "darwin":
		// cli_auth_credentials_store = "keyring" (or "auto") keeps it in
		// the Keychain instead.
		if err := linkKeychains(box); err != nil {
			return nil, fmt.Errorf("couldn't make codex's Keychain login reachable in the sandbox: %w", err)
		}
		st.keychain = true
		st.notes = append(st.notes, "no "+real+", so codex looks for its login in your Keychain, read-only")
	case errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("codex's login isn't in %s, so the sandbox can't use it. Sign in with `codex login`, keeping the login in a file (cli_auth_credentials_store = \"file\")", real)
	default:
		return nil, err
	}
	return st, nil
}

// codexAuthPath is where Codex keeps your login: $CODEX_HOME/auth.json,
// or ~/.codex/auth.json.
func codexAuthPath(box *Box) string {
	if h := box.getenv("CODEX_HOME"); filepath.IsAbs(h) {
		return filepath.Join(h, "auth.json")
	}
	return filepath.Join(box.userHome(), ".codex", "auth.json")
}

// codexLogin is the part of auth.json that says whose login it is.
type codexLogin struct {
	APIKey *string `json:"OPENAI_API_KEY"`
	Tokens *struct {
		AccountID string `json:"account_id"`
	} `json:"tokens"`
}

// checkCodexLogin accepts a refreshed auth.json only for the same account:
// otherwise a task could sign your Codex in to someone else's account, which
// would send them your later sessions.
func checkCodexLogin(orig, changed []byte) error {
	var a, b codexLogin
	if err := json.Unmarshal(orig, &a); err != nil {
		return fmt.Errorf("the original isn't valid JSON: %w", err)
	}
	if err := json.Unmarshal(changed, &b); err != nil {
		return errors.New("the agent's version isn't valid JSON")
	}
	account := func(l codexLogin) (string, bool) {
		if l.Tokens == nil {
			return "", false
		}
		return l.Tokens.AccountID, true
	}
	aID, aTokens := account(a)
	bID, bTokens := account(b)
	if aTokens != bTokens || aID != bID {
		return errors.New("it's signed in to a different account (tokens.account_id changed)")
	}
	if (a.APIKey == nil) != (b.APIKey == nil) || (a.APIKey != nil && *a.APIKey != *b.APIKey) {
		return errors.New("its API key changed")
	}
	return nil
}

func (c *Codex) Run(ctx context.Context, job Job, log io.Writer) (Result, error) {
	log = syncLog(log)
	p := &codexParser{log: log}
	cmd := command{
		agent: c.Name(),
		bin:   c.bin(),
		dir:   job.Dir,
		stdin: job.Prompt,
	}
	var lastMessage string
	if job.Box != nil {
		// In the scratch home, the one place outside the clone the agent
		// can write.
		lastMessage = filepath.Join(job.Box.Home, "codex-last-message.txt")
		cmd.box = job.Box
		cmd.prepare = func() (*setup, error) { return c.sandboxSetup(job, lastMessage) }
	} else {
		// The final message goes to a file outside the clone, so it isn't
		// mistaken for one of the agent's changes.
		f, err := os.CreateTemp("", "jove-codex-last-message-*.txt")
		if err != nil {
			return Result{}, fmt.Errorf("couldn't create a file for codex's final message: %w", err)
		}
		lastMessage = f.Name()
		f.Close()
		defer os.Remove(lastMessage)
		cmd.args = c.args(job.Dir, lastMessage)
	}
	tail, err := cmd.run(ctx, log, p.line)
	if ctx.Err() != nil {
		return Result{}, err
	}
	if err != nil || p.failed != "" {
		reported := p.failed
		if reported == "" {
			reported = p.lastError
		}
		return Result{}, failure(c.Name(), err, reported, tail)
	}
	summary := p.lastText
	read := os.ReadFile
	if job.Box != nil {
		// The agent could have swapped the file for a link to one it
		// can't read, such as an SSH key.
		read = func(path string) ([]byte, error) { return readInside(path, job.Box.Home) }
	}
	if b, err := read(lastMessage); err == nil && strings.TrimSpace(string(b)) != "" {
		summary = string(b)
	}
	return Result{Summary: strings.TrimSpace(summary)}, nil
}

// codexEvent is one line of `codex exec --json`.
type codexEvent struct {
	Type    string `json:"type"` // thread.started, turn.started, turn.completed, turn.failed, item.started, item.updated, item.completed, error
	Message string `json:"message"`
	Error   *struct {
		Message string `json:"message"`
	} `json:"error"`
	Item *struct {
		Type     string `json:"type"` // agent_message, reasoning, command_execution, file_change, mcp_tool_call, web_search, todo_list, error
		Text     string `json:"text"`
		Message  string `json:"message"`
		Command  string `json:"command"`
		ExitCode *int   `json:"exit_code"`
		Changes  []struct {
			Path string `json:"path"`
			Kind string `json:"kind"` // add, delete, update
		} `json:"changes"`
		Server string `json:"server"`
		Tool   string `json:"tool"`
		Query  string `json:"query"`
	} `json:"item"`
	Usage *struct {
		InputTokens  int64 `json:"input_tokens"`
		OutputTokens int64 `json:"output_tokens"`
	} `json:"usage"`
}

type codexParser struct {
	log       io.Writer
	lastText  string // the latest agent message
	failed    string // why the turn failed, if it did
	lastError string // the latest error event; Codex may recover from these
}

func (p *codexParser) line(b []byte) {
	var e codexEvent
	if json.Unmarshal(b, &e) != nil {
		sayText(p.log, string(b))
		return
	}
	switch e.Type {
	case "item.started":
		if e.Item != nil && e.Item.Type == "command_execution" {
			say(p.log, "$ %s", short(e.Item.Command, 160))
		}
	case "item.completed":
		if e.Item != nil {
			p.item(e)
		}
	case "turn.completed":
		if e.Usage != nil {
			say(p.log, "finished · %d tokens in, %d out", e.Usage.InputTokens, e.Usage.OutputTokens)
		}
	case "turn.failed":
		if e.Error != nil {
			p.failed = e.Error.Message
		}
		if p.failed == "" {
			p.failed = "the turn failed"
		}
	case "error":
		p.lastError = e.Message
		say(p.log, "error: %s", short(e.Message, 200))
	}
}

func (p *codexParser) item(e codexEvent) {
	it := e.Item
	switch it.Type {
	case "agent_message":
		if strings.TrimSpace(it.Text) != "" {
			sayText(p.log, it.Text)
			p.lastText = it.Text
		}
	case "reasoning":
		if t := strings.Trim(firstLine(it.Text), "* "); t != "" {
			say(p.log, "thinking: %s", short(t, 120))
		}
	case "command_execution":
		if it.ExitCode != nil && *it.ExitCode != 0 {
			say(p.log, "  exit status %d", *it.ExitCode)
		}
	case "file_change":
		verbs := map[string]string{"add": "added", "delete": "deleted", "update": "edited"}
		for _, ch := range it.Changes {
			verb := verbs[ch.Kind]
			if verb == "" {
				verb = "changed"
			}
			say(p.log, "%s %s", verb, ch.Path)
		}
	case "mcp_tool_call":
		say(p.log, "→ %s.%s", it.Server, it.Tool)
	case "web_search":
		say(p.log, "searched the web: %s", short(it.Query, 120))
	case "error":
		say(p.log, "error: %s", short(it.Message, 200))
	}
}
