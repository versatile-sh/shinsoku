package fs_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/schema"
	"github.com/versatile-sh/shinsoku/store/fs"
)

func appendRuns(t *testing.T, l fs.CacheLedger, from, to int) {
	t.Helper()
	for i := from; i < to; i++ {
		verdict := []string{schema.VerdictAgree, schema.CacheServed, schema.VerdictAgree, schema.VerdictMiss}[i%4]
		err := l.Append([]schema.CacheCheck{
			{Schema: schema.CacheLedgerSchema, Gate: "check", Step: "test", Def: "d", Tree: fmt.Sprintf("tree-%03d", i), Verdict: verdict, Commit: "c", Reason: strings.Repeat("r", 200)},
			{Schema: schema.CacheLedgerSchema, Gate: "check", Step: "lint", Def: "d", Tree: fmt.Sprintf("tree-%03d", i%7), Verdict: schema.VerdictAgree},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func agreesWithAFullRead(t *testing.T, l fs.CacheLedger) {
	t.Helper()
	fold, err := l.Fold()
	if err != nil {
		t.Fatal(err)
	}
	checks, err := l.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fold.Standings("check"), cache.Standings(checks, "check"); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func keptLedger(t *testing.T) fs.CacheLedger {
	t.Helper()
	l := fs.CacheLedger{Path: filepath.Join(t.TempDir(), "cache", "ledger.jsonl")}
	if fold, err := l.Fold(); err != nil || len(fold.Standings("check")) != 0 {
		t.Fatalf("missing ledger: %v %v", fold, err)
	}
	appendRuns(t, l, 0, 80)
	agreesWithAFullRead(t, l)
	if _, err := os.Stat(l.Path + ".fold"); err != nil {
		t.Fatalf("a ledger of %d lines left no kept fold: %v", 160, err)
	}
	return l
}

func TestTheKeptFoldSparesReadingTheLinesBeforeIt(t *testing.T) {
	l := keptLedger(t)
	data, err := os.ReadFile(l.Path)
	if err != nil {
		t.Fatal(err)
	}
	broken := bytes.Replace(data, []byte(`"schema":1`), []byte(`"schema":X`), 1)
	if err := os.WriteFile(l.Path, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Load(); err == nil {
		t.Fatal("the broken first line must fail a full read")
	}
	if _, err := l.Fold(); err != nil {
		t.Fatalf("a fold resumed from the kept one read the lines before it again: %v", err)
	}
}

func TestLinesAppendedAfterTheKeptFoldAreFolded(t *testing.T) {
	l := keptLedger(t)
	appendRuns(t, l, 80, 83)
	agreesWithAFullRead(t, l)
	appendRuns(t, l, 83, 200)
	agreesWithAFullRead(t, l)
	agreesWithAFullRead(t, l)
}

func TestAKeptFoldThatNoLongerMatchesTheLedgerIsIgnored(t *testing.T) {
	cases := map[string]func(t *testing.T, l fs.CacheLedger){
		"shorter": func(t *testing.T, l fs.CacheLedger) {
			t.Helper()
			data, _ := os.ReadFile(l.Path)
			cut := bytes.LastIndexByte(data[:len(data)/3], '\n') + 1
			if err := os.WriteFile(l.Path, data[:cut], 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"rewritten": func(t *testing.T, l fs.CacheLedger) {
			t.Helper()
			if err := os.Remove(l.Path); err != nil {
				t.Fatal(err)
			}
			appendRuns(t, l, 300, 380)
		},
		"edited before the offset": func(t *testing.T, l fs.CacheLedger) {
			t.Helper()
			data, _ := os.ReadFile(l.Path)
			i := bytes.LastIndex(data, []byte(`"verdict":"agree"`))
			copy(data[i:], `"verdict":"miss" `)
			if err := os.WriteFile(l.Path, data, 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"corrupt fold": func(t *testing.T, l fs.CacheLedger) {
			t.Helper()
			if err := os.WriteFile(l.Path+".fold", []byte(`{"schema":1,"offset":`), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			l := keptLedger(t)
			change(t, l)
			agreesWithAFullRead(t, l)
		})
	}
}

func TestABrokenLineAfterTheKeptFoldIsNamedAsByAFullRead(t *testing.T) {
	l := keptLedger(t)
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
	_, want := l.Load()
	if _, err := l.Fold(); err == nil || err.Error() != want.Error() {
		t.Fatalf("got %v, want %v", err, want)
	}
}
