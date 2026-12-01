package agents

import (
	"context"
	"encoding/json"
	"io"
	"strings"
)

// Opencode runs opencode (`opencode run`), reading its JSON events.
//
// jove sets opencode's permissions itself and ignores the repository's own
// opencode config (OPENCODE_DISABLE_PROJECT_CONFIG), so a repository can't
// loosen them or load plugins. By default the build agent reads and edits
// files in the clone, with no shell, no web access and no subagents;
// anything that would need approval is refused.
//
// With Trust, it may also run shell commands as you, use the web and start
// subagents.
type Opencode struct {
	Trust bool
	Bin   string // defaults to "opencode"
}

// opencode permissions, applied to the whole config and to the build agent
// in particular (an agent's own permissions override the top-level ones).
const (
	opencodeRestricted = `{"edit":"allow","bash":"deny","webfetch":"deny","websearch":"deny","codesearch":"deny","task":"deny"}`
	opencodeTrusted    = `{"edit":"allow","bash":"allow","webfetch":"allow","websearch":"allow","codesearch":"allow","task":"allow"}`
)

func (o *Opencode) Name() string    { return "opencode" }
func (o *Opencode) NeedsRepo() bool { return true }

// Mode says what opencode may do, for the person starting the runner.
func (o *Opencode) Mode() string {
	if o.Trust {
		return "may run any command as you, use the web and start subagents"
	}
	return "may read and edit files in the task's clone; no shell commands, web access or subagents"
}

// Check makes sure opencode is installed.
func (o *Opencode) Check() error { return lookPath(o.Name(), o.bin()) }

func (o *Opencode) bin() string {
	if o.Bin != "" {
		return o.Bin
	}
	return "opencode"
}

// args builds the command line. The prompt comes on standard input.
func (o *Opencode) args(dir string) []string {
	return []string{"run", "--format", "json", "--agent", "build", "--dir", dir}
}

// env is opencode's configuration for the run.
func (o *Opencode) env() []string {
	perm := opencodeRestricted
	if o.Trust {
		perm = opencodeTrusted
	}
	config := `{"permission":` + perm + `,"agent":{"build":{"permission":` + perm + `}}}`
	return []string{"OPENCODE_DISABLE_PROJECT_CONFIG=1", "OPENCODE_CONFIG_CONTENT=" + config}
}

func (o *Opencode) Run(ctx context.Context, job Job, log io.Writer) (Result, error) {
	log = syncLog(log)
	p := &opencodeParser{log: log}
	tail, err := command{
		agent: o.Name(),
		bin:   o.bin(),
		args:  o.args(job.Dir),
		dir:   job.Dir,
		env:   o.env(),
		stdin: job.Prompt,
	}.run(ctx, log, p.line)
	if ctx.Err() != nil {
		return Result{}, err
	}
	if err != nil || p.reported != "" {
		return Result{}, failure(o.Name(), err, p.reported, tail)
	}
	return Result{Summary: strings.TrimSpace(p.lastText)}, nil
}

// opencodeEvent is one line of `opencode run --format json`.
type opencodeEvent struct {
	Type string `json:"type"` // step_start, step_finish, tool_use, text, reasoning, error
	Part *struct {
		Type  string `json:"type"`
		Text  string `json:"text"`
		Tool  string `json:"tool"`
		State *struct {
			Status string          `json:"status"` // completed or error
			Title  string          `json:"title"`
			Input  json.RawMessage `json:"input"`
			Error  string          `json:"error"`
		} `json:"state"`
	} `json:"part"`
	Error json.RawMessage `json:"error"`
}

type opencodeParser struct {
	log      io.Writer
	lastText string
	reported string // errors opencode reported for the session
}

func (p *opencodeParser) line(b []byte) {
	var e opencodeEvent
	if json.Unmarshal(b, &e) != nil {
		// Not an event: opencode prints some notices, like refused
		// permissions, as plain text.
		sayText(p.log, string(b))
		return
	}
	switch e.Type {
	case "tool_use":
		if e.Part == nil || e.Part.State == nil {
			return
		}
		st := e.Part.State
		if st.Status == "error" {
			say(p.log, "  ✗ %s: %s", e.Part.Tool, short(firstLine(st.Error), 160))
			return
		}
		target := toolTarget(st.Input)
		if target == "" {
			target = short(st.Title, 120)
		}
		say(p.log, "→ %s %s", e.Part.Tool, target)
	case "text":
		if e.Part != nil && strings.TrimSpace(e.Part.Text) != "" {
			sayText(p.log, e.Part.Text)
			p.lastText = e.Part.Text
		}
	case "reasoning":
		if e.Part != nil {
			if t := firstLine(e.Part.Text); t != "" {
				say(p.log, "thinking: %s", short(t, 120))
			}
		}
	case "error":
		msg := messageOf(e.Error)
		if msg == "" {
			msg = "unknown error"
		}
		say(p.log, "error: %s", short(msg, 200))
		if p.reported != "" {
			p.reported += "; "
		}
		p.reported += msg
	}
}
