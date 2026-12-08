package generate

import (
	"os"
	"path/filepath"
	"testing"
)

func openRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}

func TestAWriteThatFailsHalfwayLeavesTheTreeAsItFoundIt(t *testing.T) {
	dir := t.TempDir()
	keep := filepath.Join(dir, "keep.txt")
	if err := os.WriteFile(keep, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(keep)
	if err != nil {
		t.Fatal(err)
	}
	files := []File{
		{Path: "x/y/one.txt", Data: []byte("1"), Mode: 0o644},
		{Path: "keep.txt", Data: []byte("new"), Mode: 0o755},
		{Path: "a", Data: []byte("a"), Mode: 0o644},
		{Path: "a/b", Data: []byte("b"), Mode: 0o644},
	}
	if err := writeAll(openRoot(t, dir), files, true); err == nil {
		t.Fatal("a write under a file succeeded")
	}
	left, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].Name() != "keep.txt" {
		t.Fatalf("left behind %v", left)
	}
	after, err := os.Stat(keep)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(keep); string(b) != "old" || after.Mode() != before.Mode() {
		t.Fatalf("keep.txt not restored: %q %v, was %v", b, after.Mode(), before.Mode())
	}
}

func TestAFailedWriteNeverRemovesAFileItDidNotCreate(t *testing.T) {
	dir := t.TempDir()
	theirs := filepath.Join(dir, "pkg", "README.md")
	if err := os.MkdirAll(filepath.Dir(theirs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(theirs, []byte("theirs"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := []File{
		{Path: "pkg/package.json", Data: []byte("{}"), Mode: 0o644},
		{Path: "pkg/README.md", Data: []byte("mine"), Mode: 0o644},
	}
	if err := writeAll(openRoot(t, dir), files, false); err == nil {
		t.Fatal("wrote over a file that appeared after the plan was checked")
	}
	if b, err := os.ReadFile(theirs); err != nil || string(b) != "theirs" {
		t.Fatalf("the failed run removed or changed a file it did not create: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pkg", "package.json")); err == nil {
		t.Fatal("the failed run left pkg/package.json")
	}
}
