package agents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"sort"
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
//
// In the task's sandbox (Job.Box) it gets those trusted permissions whatever
// Trust says, since the sandbox is the boundary.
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
	return opencodeConfig(perm)
}

func opencodeConfig(perm string) []string {
	config := `{"permission":` + perm + `,"agent":{"build":{"permission":` + perm + `}}}`
	return []string{"OPENCODE_DISABLE_PROJECT_CONFIG=1", "OPENCODE_CONFIG_CONTENT=" + config}
}

// opencodeProviderHosts are where each of opencode's providers lives, by
// the name its login has in auth.json.
var opencodeProviderHosts = map[string][]string{
	"opencode":       {"opencode.ai", "*.opencode.ai"},
	"opencode-go":    {"opencode.ai", "*.opencode.ai"},
	"anthropic":      {"api.anthropic.com", "console.anthropic.com"},
	"openai":         {"api.openai.com", "auth.openai.com", "chatgpt.com"},
	"openrouter":     {"openrouter.ai"},
	"github-copilot": {"api.githubcopilot.com", "*.githubcopilot.com", "api.github.com"},
	"google":         {"generativelanguage.googleapis.com"},
	"groq":           {"api.groq.com"},
	"mistral":        {"api.mistral.ai"},
	"deepseek":       {"api.deepseek.com"},
	"xai":            {"api.x.ai"},
	"togetherai":     {"api.together.xyz"},
	"fireworks-ai":   {"api.fireworks.ai"},
	"cerebras":       {"api.cerebras.ai"},
}

// sandboxSetup prepares a sandboxed run: the shell, web and subagents are
// allowed, since the sandbox is the boundary, and the repository's own
// opencode config still isn't loaded. opencode gets a copy of its login
// (auth.json), copied back if a provider's tokens were refreshed, and may
// reach models.dev (its model list) and the hosts of the providers it's
// signed in to.
func (o *Opencode) sandboxSetup(job Job) (*setup, error) {
	box := job.Box
	st := &setup{
		args:  o.args(job.Dir),
		env:   opencodeConfig(opencodeTrusted),
		hosts: []string{"models.dev"},
		roots: []string{filepath.Join(box.userHome(), ".opencode")}, // the installer
	}
	real := opencodeAuthPath(box)
	l, err := copyLoginIn(o.Name(), box, real, filepath.Join(box.Home, ".local", "share", "opencode", "auth.json"),
		sameLoginExcept("access", "refresh", "expires"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		st.hosts = append(st.hosts, opencodeProviderHosts["opencode"]...)
		st.notes = append(st.notes, "opencode has no saved login ("+real+"), so it can only use providers that need none")
		return st, nil
	case err != nil:
		return nil, err
	}
	st.logins = append(st.logins, l)
	var providers map[string]json.RawMessage
	_ = json.Unmarshal(l.orig, &providers)
	names := make([]string, 0, len(providers))
	for name := range providers {
		names = append(names, name)
	}
	sort.Strings(names)
	var unknown []string
	for _, name := range names {
		hosts, ok := opencodeProviderHosts[name]
		if !ok {
			unknown = append(unknown, name)
		}
		for _, h := range hosts {
			if !slices.Contains(st.hosts, h) {
				st.hosts = append(st.hosts, h)
			}
		}
	}
	if len(unknown) > 0 {
		st.notes = append(st.notes, "jove doesn't know where opencode's provider "+strings.Join(unknown, ", ")+" lives, so the sandbox blocks it; blocked connections are listed below")
	}
	return st, nil
}

// opencodeAuthPath is where opencode keeps your logins:
// $XDG_DATA_HOME/opencode/auth.json, or ~/.local/share/opencode/auth.json.
func opencodeAuthPath(box *Box) string {
	if d := box.getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, "opencode", "auth.json")
	}
	return filepath.Join(box.userHome(), ".local", "share", "opencode", "auth.json")
}

func (o *Opencode) Run(ctx context.Context, job Job, log io.Writer) (Result, error) {
	log = syncLog(log)
	p := &opencodeParser{log: log}
	cmd := command{
		agent: o.Name(),
		bin:   o.bin(),
		args:  o.args(job.Dir),
		dir:   job.Dir,
		env:   o.env(),
		stdin: job.Prompt,
	}
	if job.Box != nil {
		cmd.box = job.Box
		cmd.prepare = func() (*setup, error) { return o.sandboxSetup(job) }
	}
	tail, err := cmd.run(ctx, log, p.line)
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
