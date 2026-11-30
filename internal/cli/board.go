package cli

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"jove.run/jove/internal/api"
)

func boardCmd(g *globals) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "board [owner/project]",
		Short: "Show a project's task board",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := project
			if len(args) == 1 {
				ref = args[0]
			}
			owner, name, err := requireProject(ref)
			if err != nil {
				return err
			}
			c := g.client()
			tasks, err := c.ListTasks(cmd.Context(), owner, name, "")
			if err != nil {
				return err
			}
			runners, err := c.ProjectRunners(cmd.Context(), owner, name)
			if err != nil {
				return err
			}
			board := struct {
				Tasks   []api.Task   `json:"tasks"`
				Runners []api.Runner `json:"runners"`
			}{tasks, runners}
			return g.print(cmd, board, func(w io.Writer) {
				renderBoard(w, owner+"/"+name, tasks, runners, terminalWidth())
			})
		},
	}
	addProjectFlag(cmd, &project)
	return cmd
}

var boardColumns = []struct{ status, title string }{
	{api.StatusQueued, "QUEUED"},
	{api.StatusRunning, "RUNNING"},
	{api.StatusReview, "REVIEW"},
	{api.StatusDone, "DONE"},
}

const (
	boardGap     = 3
	maxBoardRows = 15
)

// renderBoard draws tasks as columns. Queued tasks appear in the order
// runners will pick them up: high priority first, then oldest first.
func renderBoard(w io.Writer, project string, tasks []api.Task, runners []api.Runner, width int) {
	cols := make([][]api.Task, len(boardColumns))
	others := map[string]int{}
	for _, t := range tasks {
		placed := false
		for i, c := range boardColumns {
			if t.Status == c.status {
				cols[i] = append(cols[i], t)
				placed = true
			}
		}
		if !placed {
			others[t.Status]++
		}
	}
	queued := cols[0]
	sort.SliceStable(queued, func(i, j int) bool {
		return priorityRank(queued[i].Priority) > priorityRank(queued[j].Priority)
	})
	done := cols[len(cols)-1]
	sort.SliceStable(done, func(i, j int) bool { return done[i].UpdatedAt.After(done[j].UpdatedAt) })

	colWidth := max((width-boardGap*(len(cols)-1))/len(cols), 16)
	line := func(cells []string) {
		var b strings.Builder
		for i, c := range cells {
			if i > 0 {
				b.WriteString(strings.Repeat(" ", boardGap))
			}
			b.WriteString(fit(c, colWidth))
		}
		fmt.Fprintln(w, strings.TrimRight(b.String(), " "))
	}

	fmt.Fprintf(w, "%s\n\n", project)
	headers := make([]string, len(cols))
	rules := make([]string, len(cols))
	cells := make([][]string, len(cols))
	rows := 0
	for i, c := range boardColumns {
		headers[i] = fmt.Sprintf("%s (%d)", c.title, len(cols[i]))
		rules[i] = strings.Repeat("─", colWidth)
		cells[i] = columnCells(cols[i])
		rows = max(rows, len(cells[i]))
	}
	line(headers)
	line(rules)
	for r := 0; r < rows; r++ {
		row := make([]string, len(cols))
		for i := range cells {
			if r < len(cells[i]) {
				row[i] = cells[i][r]
			}
		}
		line(row)
	}

	if len(tasks) == 0 {
		fmt.Fprintf(w, "\nNo tasks yet. Add one: jove task add \"<title>\" -p %s\n", project)
	}
	if len(others) > 0 {
		var parts []string
		for _, s := range api.Statuses {
			if n := others[s]; n > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", n, s))
			}
		}
		fmt.Fprintf(w, "\nalso: %s\n", strings.Join(parts, " · "))
	}
	renderRunners(w, project, runners)
}

// renderRunners shows the project's pooled capacity.
func renderRunners(w io.Writer, project string, runners []api.Runner) {
	if len(runners) == 0 {
		fmt.Fprintf(w, "\nrunners: none yet. Start one: jove runner start -p %s\n", project)
		return
	}
	online := 0
	var parts []string
	for _, r := range runners {
		state := "offline"
		if r.Online {
			online++
			state = "idle"
			if r.Current != "" {
				state = "on #" + r.Current[strings.LastIndex(r.Current, "#")+1:]
			}
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", r.Name, state))
	}
	fmt.Fprintf(w, "\nrunners: %d online · %s\n", online, strings.Join(parts, " · "))
}

// columnCells renders up to maxBoardRows lines, the last saying how many
// tasks didn't fit.
func columnCells(col []api.Task) []string {
	shown, more := col, 0
	if len(col) > maxBoardRows {
		shown, more = col[:maxBoardRows-1], len(col)-(maxBoardRows-1)
	}
	cells := make([]string, 0, len(shown)+1)
	for _, t := range shown {
		cells = append(cells, boardCell(t))
		if t.Status == api.StatusRunning && t.Runner != "" {
			cells = append(cells, "   ↳ "+t.Runner)
		}
	}
	if more > 0 {
		cells = append(cells, fmt.Sprintf("… +%d more", more))
	}
	return cells
}

func boardCell(t api.Task) string {
	mark := ""
	switch t.Priority {
	case api.PriorityHigh:
		mark = "↑ "
	case api.PriorityLow:
		mark = "↓ "
	}
	return fmt.Sprintf("#%d %s%s", t.Number, mark, t.Title)
}

func priorityRank(p string) int {
	switch p {
	case api.PriorityHigh:
		return 2
	case api.PriorityNormal:
		return 1
	}
	return 0
}

func terminalWidth() int {
	if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 {
		return min(w, 160)
	}
	return 100
}

// fit truncates or pads s to exactly width runes.
func fit(s string, width int) string {
	s = truncate(s, width)
	return s + strings.Repeat(" ", width-utf8.RuneCountInString(s))
}

func truncate(s string, width int) string {
	if utf8.RuneCountInString(s) <= width {
		return s
	}
	r := []rune(s)
	return string(r[:width-1]) + "…"
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
	return t.Local().Format("2006-01-02")
}
