package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/schema"
)

// The smallest terminal the view draws in; below it the view shows one line saying so.
const (
	MinWidth  = 20
	MinHeight = 5
)

const (
	wideFrom     = 60
	rightWidth   = 18
	maxNameCells = 24
)

var palette = map[schema.Status]string{
	schema.StatusPassed:    "32",
	schema.StatusFailed:    "31",
	schema.StatusTimedOut:  "31",
	schema.StatusCancelled: "33",
	schema.StatusSkipped:   "2",
	StatusRunning:          "36",
	StatusPending:          "2",
	StatusCached:           "35",
	StatusUnaffected:       "34",
}

// KeyHelp is the key table the ? key shows.
var KeyHelp = [][2]string{
	{"up/down, k/j", "select a task; scroll in the log pane"},
	{"enter / esc", "focus the log pane / back to the list"},
	{"pgup/pgdn, home/end", "scroll the log pane"},
	{"f", "follow the end of the log"},
	{"/", "filter tasks by text; enter keeps it, esc clears it"},
	{"e", "show only failed tasks"},
	{"o", "show the path of the full log"},
	{"c", "cancel the run, after y"},
	{"i / ctrl-z", "type into the selected interactive task / give the keys back to the view"},
	{"q, ctrl-c", "quit; a running run is cancelled first"},
	{"?", "this help"},
}

// View renders the state as exactly height lines of exactly width cells.
func View(st State, width, height int) []string {
	if width <= 0 || height <= 0 {
		return nil
	}
	out := make([]string, height)
	if width < MinWidth || height < MinHeight {
		out[0] = Fit(tooSmall(width, height), width)
		for i := 1; i < height; i++ {
			out[i] = Fit("", width)
		}
		return out
	}
	st.width, st.height = width, height
	out[0] = Fit(st.header(), width)
	out[height-1] = Fit(st.footer(), width)
	body := height - 2
	switch {
	case st.mode == modeHelp:
		copy(out[1:], st.help(width, body))
	case width >= wideFrom:
		listW := min(max(st.listNeed(), 30), width/2)
		list := st.list(listW, body)
		pane := st.pane(width-listW-1, body)
		for i := range body {
			out[1+i] = list[i] + st.paint("2", "│") + pane[i]
		}
	case st.focus == FocusLog:
		copy(out[1:], st.pane(width, body))
	default:
		copy(out[1:], st.list(width, body))
	}
	return out
}

func tooSmall(width, height int) string {
	for _, msg := range []string{
		fmt.Sprintf("terminal too small (%dx%d, needs %dx%d)", width, height, MinWidth, MinHeight),
		fmt.Sprintf("too small, needs %dx%d", MinWidth, MinHeight),
		fmt.Sprintf("too small %dx%d", MinWidth, MinHeight),
		fmt.Sprintf("needs %dx%d", MinWidth, MinHeight),
	} {
		if Width(msg) <= width {
			return msg
		}
	}
	return "small"
}

func (st *State) paint(code, s string) string {
	if !st.color || code == "" || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + reset
}

func (st *State) header() string {
	counts := map[schema.Status]int{}
	for _, t := range st.tasks {
		s := t.Status
		if s == schema.StatusTimedOut || s == schema.StatusCancelled {
			s = schema.StatusFailed
		}
		counts[s]++
	}
	elapsed := st.now.Sub(st.start)
	if st.ended {
		elapsed = st.wall
	}
	parts := []string{"shinsoku"}
	if st.ended {
		parts = append(parts, st.paint(palette[st.runStatus], strings.ToUpper(string(st.runStatus))))
	}
	parts = append(parts, duration(elapsed))
	for _, s := range []schema.Status{StatusRunning, schema.StatusPassed, schema.StatusFailed, StatusCached, StatusUnaffected, schema.StatusSkipped} {
		n := counts[s]
		if n == 0 && s != StatusRunning && s != schema.StatusPassed && s != schema.StatusFailed || st.ended && s == StatusRunning {
			continue
		}
		text := fmt.Sprintf("%s %d", s, n)
		if n > 0 {
			text = st.paint(palette[s], text)
		}
		parts = append(parts, text)
	}
	if st.note != "" {
		parts = append(parts, st.paint("2", st.note))
	}
	return strings.Join(parts, "  ")
}

func (st *State) footer() string {
	var tags []string
	if st.filter != "" && st.mode != modeFilter {
		tags = append(tags, "[/"+st.filter+"]")
	}
	if st.failedOnly {
		tags = append(tags, "[failed only]")
	}
	prefix := strings.Join(append(tags, ""), " ")
	switch {
	case st.mode == modeFilter:
		return "filter: " + st.filter + "_  (enter keeps, esc clears)"
	case st.mode == modeConfirm:
		return st.paint("33", "cancel the run? y cancels, any other key keeps it running")
	case st.mode == modeInteract:
		return st.paint("33", "typing into "+st.selected+"; ctrl-z gives the keys back to the view")
	case st.message != "":
		return prefix + st.message
	case st.ended:
		return prefix + fmt.Sprintf("run %s in %s: q quits and prints the summary", strings.ToUpper(string(st.runStatus)), duration(st.wall))
	case st.focus == FocusLog:
		follow := "off"
		if st.follow {
			follow = "on"
		}
		return prefix + "up/down pgup/pgdn home/end scroll  f follow (" + follow + ")  o path  esc back  ? keys"
	default:
		return prefix + "up/down select  enter log  / filter  e failed  o path  c cancel  ? keys  q quit"
	}
}

func (st *State) help(width, height int) []string {
	out := make([]string, height)
	lines := []string{"keys (any key closes)"}
	for _, k := range KeyHelp {
		lines = append(lines, fmt.Sprintf("  %-24s %s", k[0], k[1]))
	}
	for i := range out {
		text := ""
		if i < len(lines) {
			text = lines[i]
		}
		out[i] = Fit(text, width)
	}
	return out
}

func (st *State) listNeed() int {
	n := 0
	for _, r := range st.rows() {
		n = max(n, min(Width(r.id), maxNameCells)+4)
	}
	return n + rightWidth + 1
}

func (st *State) list(width, height int) []string {
	out := make([]string, height)
	rows := st.rows()
	at := max(0, indexOf(rows, st.selected))
	offset := max(0, at-height+1)
	for i := range out {
		k := offset + i
		switch {
		case k < len(rows):
			out[i] = st.row(rows[k], width)
		case k == 0:
			out[i] = Fit("  no task matches", width)
		default:
			out[i] = Fit("", width)
		}
	}
	return out
}

func (st *State) row(r row, width int) string {
	t := st.tasks[r.id]
	mark := "  "
	name := r.id
	if r.id == st.selected {
		mark = "> "
		if st.focus == FocusList {
			name = st.paint("1", name)
		}
	}
	left := mark + "  " + name
	status := t.Status
	right := st.paint(palette[status], fmt.Sprintf("%-10s", status)) + fmt.Sprintf(" %7s", st.taskDuration(t, status))
	if width <= rightWidth+5 {
		return Fit(left, width)
	}
	return Fit(left, width-rightWidth-1) + " " + Fit(right, rightWidth)
}

func (st *State) taskDuration(t *Task, status schema.Status) string {
	start, took := t.Start, t.Duration
	switch {
	case status == StatusRunning && !start.IsZero():
		return duration(st.now.Sub(start))
	case status == StatusPending || status == StatusRunning || took == 0:
		return ""
	default:
		return duration(took)
	}
}

func (st *State) pane(width, height int) []string {
	out := make([]string, height)
	for i := range out {
		out[i] = Fit("", width)
	}
	t := st.tasks[st.selected]
	if t == nil || height == 0 {
		return out
	}
	status := t.Status
	title := t.ID + "  " + st.paint(palette[status], string(status))
	if d := st.taskDuration(t, status); d != "" {
		title += " " + d
	}
	if t.Reason != "" {
		title += "  " + t.Reason
	}
	if st.focus == FocusLog {
		title = st.paint("1", "▌") + title
	}
	out[0] = Fit(title, width)
	if height == 1 {
		return out
	}
	where := "full log: " + t.Log
	switch {
	case t.Log == "":
		where = "no log yet"
	case t.Out.Dropped() > 0:
		where = fmt.Sprintf("%d earlier lines only in the full log: %s", t.Out.Dropped(), t.Log)
	}
	out[1] = Fit(st.paint("2", where), width)
	lines := height - 2
	top := st.top
	if st.follow {
		top = max(t.Out.Dropped(), t.Out.Total()-lines)
	}
	for i := range lines {
		line := t.Out.Line(top + i)
		if !st.color {
			line = Strip(line)
		}
		out[2+i] = Fit(line, width)
	}
	return out
}

func duration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	d = d.Round(time.Second)
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}
