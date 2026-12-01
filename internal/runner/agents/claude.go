package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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

func (c *Claude) Run(ctx context.Context, job Job, log io.Writer) (Result, error) {
	log = syncLog(log)
	p := &claudeParser{log: log}
	tail, err := command{
		agent: c.Name(),
		bin:   c.bin(),
		args:  c.args(),
		dir:   job.Dir,
		unset: []string{"CLAUDECODE"}, // set inside a Claude Code session; it would refuse to start
		stdin: job.Prompt,
	}.run(ctx, log, p.line)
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
