package app

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/versatile-sh/shinsoku/port"
)

func TestWatchUnitsJoinTasksThatShareAStepAndKeepPersistentOnesApart(t *testing.T) {
	g := port.Gate{Steps: []port.Step{{ID: "ui#build"}, {ID: "dev", Persistent: true}}}
	closures := map[string][]string{
		"ui#lint":  {"ui#build", "ui#lint"},
		"web#lint": {"ui#build", "web#build", "web#lint"},
		"api#lint": {"api#lint"},
		"dev":      {"ui#build", "dev"},
	}
	units := watchUnits(g, slices.Collect(maps.Keys(closures)), closures)
	var names []string
	for n := range units {
		names = append(names, n)
	}
	slices.Sort(names)
	if want := []string{"api#lint", "dev", "ui#lint web#lint"}; !slices.Equal(names, want) {
		t.Fatalf("units %v, want %v", names, want)
	}
	if u := units["ui#lint web#lint"]; len(u.closure) != 4 || !u.closure["web#build"] {
		t.Fatalf("closure %v, want the union of both tasks", u.closure)
	}
}

func TestContentHashesDropOnlyARewriteWithTheSameContent(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := newContentHashes(dir)
	write("1")
	if got := c.unchanged([]string{"a.txt"}); len(got) != 0 {
		t.Fatalf("a first sighting counted as unchanged: %v", got)
	}
	write("1")
	if got := c.unchanged([]string{"a.txt"}); !slices.Equal(got, []string{"a.txt"}) {
		t.Fatalf("a rewrite with the same content counted as a change: %v", got)
	}
	write("2")
	if got := c.unchanged([]string{"a.txt"}); len(got) != 0 {
		t.Fatalf("new content counted as unchanged: %v", got)
	}
	write("1")
	if got := c.unchanged([]string{"a.txt"}); len(got) != 0 {
		t.Fatalf("a revert counted as unchanged: %v", got)
	}
	c.reset()
	if got := c.unchanged([]string{"a.txt"}); len(got) != 0 {
		t.Fatalf("a path seen before a reset counted as unchanged: %v", got)
	}
	mode := os.FileMode(0o755)
	if runtime.GOOS == "windows" {
		mode = 0o444
	}
	if err := os.Chmod(filepath.Join(dir, "a.txt"), mode); err != nil {
		t.Fatal(err)
	}
	if got := c.unchanged([]string{"a.txt"}); len(got) != 0 {
		t.Fatalf("a mode change counted as unchanged: %v", got)
	}
	if err := os.Chmod(filepath.Join(dir, "a.txt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if got := c.unchanged([]string{"a.txt"}); len(got) != 0 {
		t.Fatalf("a removal counted as unchanged: %v", got)
	}
}

func TestStepLocksRunAPersistentUnitsNeedsUnderTheLockThenTheServerUnderItsOwn(t *testing.T) {
	g := port.Gate{Steps: []port.Step{{ID: "build"}, {ID: "dev", Persistent: true, Needs: []string{"build"}}}}
	l := &stepLocks{held: map[string]chan struct{}{}}
	var calls [][]string
	err := l.run(t.Context(), g, "dev", nil, func(args []string) error {
		if len(args) > 1 {
			if _, err := l.acquire(canceled(t), []string{args[1]}); err == nil {
				t.Errorf("%s was not locked while its run went on", args[1])
			}
		}
		calls = append(calls, args)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"--only", "build"}, {"--only", "dev"}}; !slices.EqualFunc(calls, want, slices.Equal) {
		t.Fatalf("runs %v, want %v", calls, want)
	}
	release, err := l.acquire(t.Context(), []string{"build"})
	if err != nil {
		t.Fatalf("build stayed locked while the server ran: %v", err)
	}
	release()
}

func canceled(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx
}
