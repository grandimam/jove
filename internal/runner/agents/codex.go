package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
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

func (c *Codex) Run(ctx context.Context, job Job, log io.Writer) (Result, error) {
	// The final message goes to a file outside the clone, so it isn't
	// mistaken for one of the agent's changes.
	f, err := os.CreateTemp("", "jove-codex-last-message-*.txt")
	if err != nil {
		return Result{}, fmt.Errorf("couldn't create a file for codex's final message: %w", err)
	}
	lastMessage := f.Name()
	f.Close()
	defer os.Remove(lastMessage)

	log = syncLog(log)
	p := &codexParser{log: log}
	tail, err := command{
		agent: c.Name(),
		bin:   c.bin(),
		args:  c.args(job.Dir, lastMessage),
		dir:   job.Dir,
		stdin: job.Prompt,
	}.run(ctx, log, p.line)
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
	if b, err := os.ReadFile(lastMessage); err == nil && strings.TrimSpace(string(b)) != "" {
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
