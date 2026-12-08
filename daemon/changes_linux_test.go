package daemon

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/port"
)

func changes(t *testing.T, root string) *watcher {
	t.Helper()
	ticks := make(chan time.Time)
	pw, err := Changes{Root: root, MaxWatches: 1000, Skip: func(dir string) bool { return path.Base(dir) == "node_modules" },
		Ticker: func(time.Duration) (<-chan time.Time, func()) { return ticks, func() {} }, Now: fixedClock}.Start()
	if err != nil {
		t.Fatal(err)
	}
	w := pw.(started).w
	t.Cleanup(w.close)
	return w
}

func taken(t *testing.T, w *watcher) []string {
	t.Helper()
	paths, err := w.take()
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestChangesNamesEachChangedFile(t *testing.T) {
	root := tree(t)
	write(t, filepath.Join(root, "node_modules/x/index.js"), "1")
	w := changes(t, root)
	if got := taken(t, w); len(got) != 0 {
		t.Fatalf("the first take holds %v, want nothing: the baseline is not a change", got)
	}
	write(t, filepath.Join(root, "src/b.go"), "2")
	write(t, filepath.Join(root, "new/dir/d.go"), "1")
	if err := os.Remove(filepath.Join(root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, ".git/refs/heads/main"), "2")
	write(t, filepath.Join(root, ".shinsoku/runs/y/report.json"), "1")
	write(t, filepath.Join(root, "node_modules/x/index.js"), "2")
	want := []string{"a.txt", "new/dir/d.go", "src/b.go"}
	if got := taken(t, w); !slices.Equal(got, want) {
		t.Fatalf("changed %v, want %v", got, want)
	}
	if got := taken(t, w); len(got) != 0 {
		t.Fatalf("a second take holds %v, want nothing new", got)
	}
}

func TestChangesEmitsLostAfterARewatch(t *testing.T) {
	root := tree(t)
	w := changes(t, root)
	if err := os.Rename(filepath.Join(root, "src/deep"), filepath.Join(root, "moved")); err != nil {
		t.Fatal(err)
	}
	if got := taken(t, w); !slices.Contains(got, port.Lost) {
		t.Fatalf("changed %v after a folder moved, want port.Lost", got)
	}
}

func TestChangesRefusesATreeWithAHardLinkSoTheCallerScans(t *testing.T) {
	root := tree(t)
	if err := os.Link(filepath.Join(root, "a.txt"), filepath.Join(root, "src/linked.txt")); err != nil {
		t.Fatal(err)
	}
	_, err := Changes{Root: root, Ticker: func(time.Duration) (<-chan time.Time, func()) { return nil, func() {} }, Now: fixedClock}.Start()
	if err == nil || !strings.Contains(err.Error(), "hard link") {
		t.Fatalf("err %v, want a refusal naming the hard link", err)
	}
}

func TestChangesWatchEmitsOnATickAndStopsWithItsContext(t *testing.T) {
	root := tree(t)
	ticks := make(chan time.Time)
	pw, err := Changes{Root: root, Ticker: func(time.Duration) (<-chan time.Time, func()) { return ticks, func() {} }, Now: fixedClock}.Start()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	got := make(chan []string, 1)
	done := make(chan error, 1)
	go func() { done <- pw.Watch(ctx, func(p []string) { got <- p }) }()
	write(t, filepath.Join(root, "src/b.go"), "3")
	ticks <- time.Now()
	if p := <-got; !slices.Equal(p, []string{"src/b.go"}) {
		t.Fatalf("emitted %v", p)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func fixedClock() time.Time { return time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC) }
