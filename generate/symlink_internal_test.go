//go:build unix

package generate

import (
	"os"
	"path/filepath"
	"testing"
)

func linkedProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "target.txt"), []byte("target"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../target.txt", filepath.Join(dir, "pkg", "README.md")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestForceReplacesALinkInsteadOfWritingThroughIt(t *testing.T) {
	dir := linkedProject(t)
	if err := Write(openRoot(t, dir), []File{{Path: "pkg/README.md", Data: []byte("mine"), Mode: 0o644}}, true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "target.txt")); string(b) != "target" {
		t.Fatalf("the link target was written: %q", b)
	}
	info, err := os.Lstat(filepath.Join(dir, "pkg", "README.md"))
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("pkg/README.md is not a regular file: %v %v", info, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "pkg", "README.md")); string(b) != "mine" {
		t.Fatalf("pkg/README.md holds %q", b)
	}
}

func TestAFailedWritePutsAReplacedLinkBack(t *testing.T) {
	dir := linkedProject(t)
	files := []File{
		{Path: "pkg/README.md", Data: []byte("mine"), Mode: 0o644},
		{Path: "a", Data: []byte("a"), Mode: 0o644},
		{Path: "a/b", Data: []byte("b"), Mode: 0o644},
	}
	if err := writeAll(openRoot(t, dir), files, true); err == nil {
		t.Fatal("a write under a file succeeded")
	}
	if got, err := os.Readlink(filepath.Join(dir, "pkg", "README.md")); err != nil || got != "../target.txt" {
		t.Fatalf("the link was not put back: %q %v", got, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "target.txt")); string(b) != "target" {
		t.Fatalf("the link target changed: %q", b)
	}
}
