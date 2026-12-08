package fs_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/versatile-sh/shinsoku/cache/fs"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

func key(n int) string {
	return fmt.Sprintf("%064x", n)
}

func TestPutThenGetReturnsTheEntryUnderItsTwoDigitFolder(t *testing.T) {
	c := fs.Cache{Root: t.TempDir()}
	if _, found, err := c.Get(key(1)); found || err != nil {
		t.Fatalf("empty cache: %v %v", found, err)
	}
	e := port.CacheEntry{Step: "test", Part: "test#01", Status: schema.StatusPassed, ExitCode: 0, LogTail: []string{"ok"}}
	if err := c.Put(key(1), e); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(c.Root, "00", key(1)+".json")); err != nil {
		t.Fatal(err)
	}
	got, found, err := c.Get(key(1))
	if err != nil || !found || got.Key != key(1) || got.Step != "test" || got.ExitCode != e.ExitCode || len(got.LogTail) != 1 || got.LogTail[0] != "ok" {
		t.Fatalf("%+v %v %v", got, found, err)
	}
}

func TestACorruptEntryIsAnErrorWrappingErrCorrupt(t *testing.T) {
	c := fs.Cache{Root: t.TempDir()}
	if err := c.Put(key(2), port.CacheEntry{Step: "s"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(c.Root, "00", key(2)+".json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, found, err := c.Get(key(2)); found || !errors.Is(err, port.ErrCorrupt) {
		t.Fatalf("%v %v", found, err)
	}
	if err := os.WriteFile(path, []byte(`{"key":"`+key(3)+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Get(key(2)); !errors.Is(err, port.ErrCorrupt) {
		t.Fatalf("an entry under another key: %v", err)
	}
}

func TestConcurrentPutsLeaveOneWholeEntry(t *testing.T) {
	c := fs.Cache{Root: t.TempDir()}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			if err := c.Put(key(7), port.CacheEntry{Step: "s", LogTail: []string{strings.Repeat(fmt.Sprint(i%10), 4096)}}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got, found, err := c.Get(key(7))
	if err != nil || !found || len(got.LogTail) != 1 || len(got.LogTail[0]) != 4096 || strings.Count(got.LogTail[0], got.LogTail[0][:1]) != 4096 {
		t.Fatalf("%v %v %+v", found, err, got.LogTail)
	}
	left, err := filepath.Glob(filepath.Join(c.Root, "00", "*.tmp"))
	if err != nil || len(left) != 0 {
		t.Fatalf("temporary files left: %v %v", left, err)
	}
}

func TestDeleteListAndBadKeys(t *testing.T) {
	c := fs.Cache{Root: t.TempDir()}
	if items, err := c.List(); err != nil || len(items) != 0 {
		t.Fatalf("empty list %v %v", items, err)
	}
	for i, step := range []string{"a", "b"} {
		if err := c.Put(key(i+10), port.CacheEntry{Step: step}); err != nil {
			t.Fatal(err)
		}
	}
	items, err := c.List()
	if err != nil || len(items) != 2 || items[0].Step != "a" || items[1].Step != "b" || items[0].Bytes == 0 {
		t.Fatalf("%+v %v", items, err)
	}
	if ok, err := c.Delete(key(10)); !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	if ok, err := c.Delete(key(10)); ok || err != nil {
		t.Fatalf("second delete %v %v", ok, err)
	}
	if _, _, err := c.Get("../etc/passwd"); !errors.Is(err, port.ErrInvalid) {
		t.Fatalf("bad key: %v", err)
	}
	if err := c.Put("ZZ", port.CacheEntry{}); !errors.Is(err, port.ErrInvalid) {
		t.Fatalf("bad key put: %v", err)
	}
}

func TestAnArtifactIsStagedCommittedOpenedAndDeletedWithItsEntry(t *testing.T) {
	c := fs.Cache{Root: t.TempDir()}
	src := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(src, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	digests, err := c.Stage(key(7), "run/step", []port.Blob{{Name: "log", Path: src, Tail: 4}, {Name: "f0", Path: src}})
	if err != nil || len(digests) != 2 || digests[0] == digests[1] {
		t.Fatalf("%v %v", digests, err)
	}
	if _, err := c.Open(key(7), "log"); err == nil {
		t.Fatal("a staged blob is readable before the commit")
	}
	if err := c.Commit(key(7), "run/step"); err != nil {
		t.Fatal(err)
	}
	r, err := c.Open(key(7), "log")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(r)
	_ = r.Close()
	if string(data) != "6789" {
		t.Fatalf("tail = %q", data)
	}
	if err := c.Put(key(7), port.CacheEntry{Step: "s"}); err != nil {
		t.Fatal(err)
	}
	items, _ := c.List()
	if len(items) != 1 || items[0].Bytes < 14 {
		t.Fatalf("size must count the blobs: %+v", items)
	}
	if _, err := c.Open(key(7), "../x"); err == nil {
		t.Fatal("a blob name may not climb out of the artifact")
	}
	if ok, err := c.Delete(key(7)); !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	if _, err := c.Open(key(7), "f0"); err == nil {
		t.Fatal("deleting an entry must delete its blobs")
	}
}

func TestADroppedStageLeavesNothingBehind(t *testing.T) {
	c := fs.Cache{Root: t.TempDir()}
	src := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(src, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Stage(key(8), "t", []port.Blob{{Name: "f0", Path: src}}); err != nil {
		t.Fatal(err)
	}
	c.Drop(key(8), "t")
	if err := c.Commit(key(8), "t"); err == nil {
		t.Fatal("a dropped stage was committed")
	}
}
