package fs_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/versatile-sh/shinsoku/schema"
	"github.com/versatile-sh/shinsoku/store/fs"
)

func TestLedgerAppendsWholeLines(t *testing.T) {
	l := fs.CacheLedger{Path: filepath.Join(t.TempDir(), "cache", "ledger.jsonl")}
	if got, err := l.Load(); err != nil || got != nil {
		t.Fatalf("missing ledger: %v %v", got, err)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			if err := l.Append([]schema.CacheCheck{{Schema: schema.CacheLedgerSchema, Gate: "check", Commit: strings.Repeat("c", i+1)}}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got, err := l.Load()
	if err != nil || len(got) != 20 {
		t.Fatalf("%d entries, %v", len(got), err)
	}
	f, err := os.OpenFile(l.Path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("{broken\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Load(); err == nil || !strings.Contains(err.Error(), "line 21") {
		t.Fatalf("a broken line is named: %v", err)
	}
}
