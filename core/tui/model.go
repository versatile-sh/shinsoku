// Package tui is the pure model of the interactive run view: tasks in plan order, their state, the log pane and the keys.
// State is owned by one goroutine: Update returns the next state and may reuse the output rings it holds.
package tui

import (
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/schema"
)

// The statuses the view shows besides those of schema: a task waiting, running, served from a cache or left out of the run.
const (
	StatusPending    schema.Status = "pending"
	StatusRunning    schema.Status = "running"
	StatusCached     schema.Status = "cached"
	StatusUnaffected schema.Status = "unaffected"
)

// Focus is the pane that takes the arrow keys.
type Focus int

// The panes.
const (
	FocusList Focus = iota
	FocusLog
)

type mode int

const (
	modeNormal mode = iota
	modeFilter
	modeConfirm
	modeHelp
	modeInteract
)

// Planned is one step of the run in plan order; an Interactive one takes the keys typed while it is focused.
type Planned struct {
	ID          string
	Interactive bool
}

// Options configure a new state: the run start, colour, the lines kept per task and the run directory shown to the user.
type Options struct {
	Start   time.Time
	Color   bool
	Lines   int
	RunPath string
}

// Task is one row: a step.
type Task struct {
	ID          string
	Log         string
	Status      schema.Status
	Reason      string
	Start       time.Time
	Duration    time.Duration
	Out         *Ring
	Interactive bool
	started     bool
}

// State is everything the view shows; build it with New and change it only through Update.
type State struct {
	order      []string
	tasks      map[string]*Task
	selected   string
	focus      Focus
	mode       mode
	filter     string
	failedOnly bool
	follow     bool
	top        int
	start      time.Time
	now        time.Time
	width      int
	height     int
	color      bool
	lines      int
	runPath    string
	ended      bool
	runStatus  schema.Status
	wall       time.Duration
	message    string
	note       string
	cancel     bool
	quitting   bool
	input      []byte
}

// New returns the state of a run about to start with the given steps.
func New(opts Options, steps []Planned) State {
	st := State{tasks: map[string]*Task{}, follow: true, start: opts.Start, now: opts.Start, color: opts.Color, lines: opts.Lines, runPath: opts.RunPath, width: 80, height: 24}
	if st.lines <= 0 {
		st.lines = DefaultLines
	}
	for _, s := range steps {
		st.task(s.ID).Interactive = s.Interactive
	}
	if len(st.order) > 0 {
		st.selected = st.order[0]
	}
	return st
}

// Event is something that changes the state.
type Event interface{ event() }

// Started says a step began; Log is the path of its full log as shown to the user.
type Started struct {
	ID  string
	Log string
	At  time.Time
}

// Output is a chunk of what a task wrote to its log.
type Output struct {
	ID   string
	Data []byte
}

// Finished says a task ended with a status, as the run record has it.
type Finished struct {
	ID     string
	Log    string
	Status schema.Status
	Reason string
	Wall   time.Duration
}

// Ended says the whole run ended.
type Ended struct {
	Status schema.Status
	Wall   time.Duration
}

// Note is a line the run printed for the user, such as a split plan.
type Note struct{ Text string }

// KeyPressed is a key the user pressed.
type KeyPressed struct{ Key Key }

// Resized is the new terminal size.
type Resized struct{ Width, Height int }

// Tick moves the clock of the view.
type Tick struct{ Now time.Time }

func (Started) event()    {}
func (Output) event()     {}
func (Finished) event()   {}
func (Ended) event()      {}
func (Note) event()       {}
func (KeyPressed) event() {}
func (Resized) event()    {}
func (Tick) event()       {}

// KeyCode names a key; KeyRune carries a printable rune.
type KeyCode int

// The keys the view understands.
const (
	KeyRune KeyCode = iota
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyPageUp
	KeyPageDown
	KeyHome
	KeyEnd
	KeyEnter
	KeyEsc
	KeyBackspace
	KeyCtrlC
	KeyCtrlZ
	KeyTab
)

// Key is one key press.
type Key struct {
	Code KeyCode
	Rune rune
}

// Cancel reports whether the user asked to cancel the run.
func (st State) Cancel() bool { return st.cancel }

// Quit reports whether the view should close: the run ended and nothing is left to read, or the user quit.
func (st State) Quit() bool { return st.ended && (st.quitting || st.runStatus == schema.StatusPassed) }

// Ended reports whether the run ended.
func (st State) Ended() bool { return st.ended }

// Interacting is the task that takes the keys typed, or "" when the view takes them.
func (st State) Interacting() string {
	if st.mode == modeInteract {
		return st.selected
	}
	return ""
}

// Input is what the last key sends to the task named by Interacting.
func (st State) Input() []byte { return st.input }

// Selected is the id of the selected row.
func (st State) Selected() string { return st.selected }

// Task returns the task with id, or nil.
func (st State) Task(id string) *Task { return st.tasks[id] }

func (st *State) task(id string) *Task {
	if t, ok := st.tasks[id]; ok {
		return t
	}
	t := &Task{ID: id, Status: StatusPending, Out: NewRing(st.lines)}
	st.tasks[id] = t
	st.order = append(st.order, id)
	return t
}

// Update returns the state after one event.
func Update(st State, ev Event) State {
	switch e := ev.(type) {
	case Started:
		t := st.task(e.ID)
		t.Status, t.Start, t.started = StatusRunning, e.At, true
		if e.Log != "" {
			t.Log = e.Log
		}
	case Output:
		if t := st.tasks[e.ID]; t != nil {
			_, _ = t.Out.Write(e.Data)
		}
	case Finished:
		st.finish(e)
	case Ended:
		st.ended, st.runStatus, st.wall = true, e.Status, e.Wall
		if st.mode == modeConfirm {
			st.mode = modeNormal
		}
	case Note:
		st.note = strings.TrimSpace(e.Text)
	case KeyPressed:
		st.key(e.Key)
	case Resized:
		st.width, st.height = e.Width, e.Height
	case Tick:
		st.now = e.Now
	}
	st.clamp()
	return st
}

func (st *State) finish(e Finished) {
	if st.mode == modeInteract && e.ID == st.selected {
		st.mode = modeNormal
	}
	t := st.task(e.ID)
	t.Status, t.Reason, t.Duration = e.Status, e.Reason, e.Wall
	if e.Log != "" {
		t.Log = e.Log
	}
}

func (st *State) key(k Key) {
	st.message, st.input = "", nil
	if st.mode == modeInteract {
		if k.Code == KeyCtrlZ {
			st.mode, st.message = modeNormal, "left the task; keys drive the view again"
			return
		}
		st.input = Encode(k)
		return
	}
	if k.Code == KeyCtrlC {
		st.mode = modeNormal
		st.quit()
		return
	}
	switch st.mode {
	case modeFilter:
		st.filterKey(k)
		return
	case modeConfirm:
		st.mode = modeNormal
		if k.Code == KeyRune && (k.Rune == 'y' || k.Rune == 'Y') {
			st.cancel = true
			st.message = "cancelling the run"
		}
		return
	case modeHelp:
		st.mode = modeNormal
		return
	}
	if k.Code == KeyRune && k.Rune == 'q' {
		st.quit()
		return
	}
	if st.focus == FocusLog {
		st.logKey(k)
		return
	}
	st.listKey(k)
}

func (st *State) quit() {
	st.quitting = true
	if !st.ended {
		st.cancel = true
		st.message = "cancelling the run, then quitting"
	}
}

func (st *State) listKey(k Key) {
	rows := st.rows()
	at := indexOf(rows, st.selected)
	switch {
	case k.Code == KeyUp || k.Rune == 'k' && k.Code == KeyRune:
		st.selectAt(rows, at-1)
	case k.Code == KeyDown || k.Rune == 'j' && k.Code == KeyRune:
		st.selectAt(rows, at+1)
	case k.Code == KeyHome:
		st.selectAt(rows, 0)
	case k.Code == KeyEnd:
		st.selectAt(rows, len(rows)-1)
	case k.Code == KeyEnter:
		st.focus, st.follow = FocusLog, true
	case k.Code == KeyRune:
		st.command(k.Rune)
	}
}

func (st *State) command(r rune) {
	switch r {
	case '/':
		st.mode = modeFilter
	case 'e':
		st.failedOnly = !st.failedOnly
	case 'o':
		if t := st.tasks[st.selected]; t != nil && t.Log != "" {
			st.message = "log " + t.Log
		} else {
			st.message = "no log for this row"
		}
	case 'c':
		if !st.ended && !st.cancel {
			st.mode = modeConfirm
		}
	case 'i':
		st.interact()
	case '?':
		st.mode = modeHelp
	}
}

func (st *State) logKey(k Key) {
	page := max(1, st.logLines()-1)
	switch {
	case k.Code == KeyEsc:
		st.focus = FocusList
	case k.Code == KeyUp || k.Code == KeyRune && k.Rune == 'k':
		st.scroll(-1)
	case k.Code == KeyDown || k.Code == KeyRune && k.Rune == 'j':
		st.scroll(1)
	case k.Code == KeyPageUp:
		st.scroll(-page)
	case k.Code == KeyPageDown:
		st.scroll(page)
	case k.Code == KeyHome:
		st.follow, st.top = false, 0
	case k.Code == KeyEnd:
		st.follow = true
	case k.Code == KeyRune && k.Rune == 'f':
		st.follow = !st.follow
		if !st.follow {
			st.top = st.tailTop()
		}
	case k.Code == KeyRune && k.Rune == 'o':
		st.command('o')
	case k.Code == KeyRune && k.Rune == '?':
		st.mode = modeHelp
	case k.Code == KeyRune && k.Rune == 'c':
		st.command('c')
	case k.Code == KeyRune && k.Rune == 'i':
		st.interact()
	}
}

func (st *State) interact() {
	t := st.tasks[st.selected]
	switch {
	case t == nil || !t.Interactive:
		st.message = "this task is not interactive (fix: interactive: true with persistent: true)"
	case t.Status != StatusRunning:
		st.message = "this task is not running"
	default:
		st.mode, st.focus, st.follow = modeInteract, FocusLog, true
	}
}

var keyBytes = map[KeyCode]string{
	KeyUp: "\x1b[A", KeyDown: "\x1b[B", KeyRight: "\x1b[C", KeyLeft: "\x1b[D", KeyHome: "\x1b[H", KeyEnd: "\x1b[F",
	KeyPageUp: "\x1b[5~", KeyPageDown: "\x1b[6~", KeyEnter: "\r", KeyEsc: "\x1b", KeyBackspace: "\x7f", KeyCtrlC: "\x03",
	KeyCtrlZ: "\x1a", KeyTab: "\t",
}

// Encode returns the bytes a terminal sends for k.
func Encode(k Key) []byte {
	if k.Code == KeyRune {
		return []byte(string(k.Rune))
	}
	return []byte(keyBytes[k.Code])
}

func (st *State) filterKey(k Key) {
	switch k.Code {
	case KeyEnter:
		st.mode = modeNormal
	case KeyEsc:
		st.mode, st.filter = modeNormal, ""
	case KeyBackspace:
		if r := []rune(st.filter); len(r) > 0 {
			st.filter = string(r[:len(r)-1])
		}
	case KeyRune:
		st.filter += string(k.Rune)
	}
}

func (st *State) scroll(n int) {
	if st.follow {
		st.top = st.tailTop()
	}
	st.follow = false
	st.top += n
	if st.top >= st.tailTop() {
		st.top, st.follow = st.tailTop(), true
	}
}

func (st *State) selectAt(rows []row, i int) {
	if len(rows) == 0 {
		return
	}
	i = min(max(i, 0), len(rows)-1)
	if rows[i].id != st.selected {
		st.selected, st.follow, st.top = rows[i].id, true, 0
	}
}

func (st *State) clamp() {
	rows := st.rows()
	if len(rows) > 0 && indexOf(rows, st.selected) < 0 {
		st.selected = rows[0].id
	}
	if t := st.tasks[st.selected]; t != nil && !st.follow {
		st.top = min(max(st.top, t.Out.Dropped()), st.tailTop())
	}
}

func (st *State) tailTop() int {
	t := st.tasks[st.selected]
	if t == nil {
		return 0
	}
	return max(t.Out.Dropped(), t.Out.Total()-st.logLines())
}

type row struct {
	id string
}

func indexOf(rows []row, id string) int {
	for i, r := range rows {
		if r.id == id {
			return i
		}
	}
	return -1
}

func (st *State) rows() []row {
	var out []row
	for _, id := range st.order {
		if st.visible(st.tasks[id]) {
			out = append(out, row{id: id})
		}
	}
	return out
}

func (st *State) visible(t *Task) bool {
	if st.failedOnly && !failure(t.Status) {
		return false
	}
	if st.filter == "" {
		return true
	}
	return strings.Contains(strings.ToLower(t.ID), strings.ToLower(st.filter))
}

func failure(s schema.Status) bool {
	return s == schema.StatusFailed || s == schema.StatusTimedOut || s == schema.StatusCancelled
}

func (st *State) paneHeight() int {
	return max(0, st.height-2)
}

func (st *State) logLines() int {
	return max(1, st.paneHeight()-2)
}
