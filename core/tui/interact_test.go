package tui

import (
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/schema"
)

func TestInteractSendsKeysToTheFocusedTaskUntilCtrlZ(t *testing.T) {
	t.Parallel()
	st := New(Options{Start: t0}, []Planned{{ID: "dev", Interactive: true}, {ID: "lint"}})
	st = Update(st, Resized{Width: 80, Height: 24})
	st = press(st, runeKey('i'))
	if st.Interacting() != "" || !strings.Contains(st.message, "not running") {
		t.Fatalf("a task that is not running took the keys: %q", st.message)
	}
	st = Update(st, Started{ID: "dev", At: t0})
	st = Update(st, Started{ID: "lint", At: t0})
	st = press(st, runeKey('j'), runeKey('i'))
	if st.Interacting() != "" || !strings.Contains(st.message, "not interactive") {
		t.Fatalf("a task that is not interactive took the keys: %q", st.message)
	}
	st = press(st, runeKey('k'), runeKey('i'))
	if st.Interacting() != "dev" || st.focus != FocusLog {
		t.Fatalf("i did not focus dev: %q", st.Interacting())
	}
	if !strings.Contains(View(st, 80, 24)[23], "typing into dev") {
		t.Fatal("the footer does not say where the keys go")
	}
	var sent string
	for _, k := range []Key{runeKey('q'), runeKey('é'), {Code: KeyEnter}, {Code: KeyUp}, {Code: KeyCtrlC}, {Code: KeyTab}} {
		st = press(st, k)
		sent += string(st.Input())
	}
	if sent != "qé\r\x1b[A\x03\t" || st.Quit() || st.Cancel() {
		t.Fatalf("sent %q quit %v cancel %v", sent, st.Quit(), st.Cancel())
	}
	st = press(st, Key{Code: KeyCtrlZ})
	if st.Interacting() != "" || st.Input() != nil {
		t.Fatal("ctrl-z did not give the keys back")
	}
	st = press(st, runeKey('i'))
	st = Update(st, Finished{ID: "dev", Status: schema.StatusPassed})
	if st.Interacting() != "" {
		t.Fatal("a finished task still takes the keys")
	}
}
