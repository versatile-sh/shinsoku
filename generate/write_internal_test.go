package generate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAWriteThatFailsHalfwayLeavesTheTreeAsItFoundIt(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	files := []File{
		{Path: "x/y/one.txt", Data: []byte("1"), Mode: 0o644},
		{Path: "keep.txt", Data: []byte("new"), Mode: 0o644},
		{Path: "a", Data: []byte("a"), Mode: 0o644},
		{Path: "a/b", Data: []byte("b"), Mode: 0o644},
	}
	if err := writeAll(root, files, true); err == nil {
		t.Fatal("a write under a file succeeded")
	}
	left, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].Name() != "keep.txt" {
		t.Fatalf("left behind %v", left)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "keep.txt")); string(b) != "old" {
		t.Fatalf("keep.txt not restored: %q", b)
	}
}
