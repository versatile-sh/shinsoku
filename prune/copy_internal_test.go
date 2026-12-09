package prune

import (
	"errors"
	iofs "io/fs"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestCopyFilesOpensEachDirectoryOnceAndCopiesEveryFile(t *testing.T) {
	srcDir, dstDir := t.TempDir(), t.TempDir()
	var files []string
	for _, dir := range []string{"packages/a/src", "packages/b/src"} {
		if err := os.MkdirAll(filepath.Join(srcDir, filepath.FromSlash(dir)), 0o755); err != nil {
			t.Fatal(err)
		}
		for i := range 200 {
			rel := dir + "/m" + strconv.Itoa(i) + ".js"
			if err := os.WriteFile(filepath.Join(srcDir, filepath.FromSlash(rel)), []byte(rel), 0o644); err != nil {
				t.Fatal(err)
			}
			files = append(files, rel)
		}
	}
	if err := os.WriteFile(filepath.Join(srcDir, "package.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	files = append(files, "package.json")
	src, dst := openRoot(t, srcDir), openRoot(t, dstDir)
	opened, err := copyFiles(src, dst, files)
	if err != nil {
		t.Fatal(err)
	}
	if opened != 3 {
		t.Fatalf("copyFiles opened %d directories for 401 files in 3 directories, want 3", opened)
	}
	for _, rel := range files {
		want, _ := os.ReadFile(filepath.Join(srcDir, filepath.FromSlash(rel)))
		got, err := os.ReadFile(filepath.Join(dstDir, filepath.FromSlash(rel)))
		if err != nil || string(got) != string(want) {
			t.Fatalf("%s: got %q, %v; want %q", rel, got, err, want)
		}
	}
}

func TestCopyFilesReportsTheFirstMissingFileInOrder(t *testing.T) {
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := copyFiles(openRoot(t, srcDir), openRoot(t, t.TempDir()), []string{"a.txt", "b.txt", "c.txt"})
	var pathErr *iofs.PathError
	if !errors.As(err, &pathErr) || pathErr.Path != "b.txt" {
		t.Fatalf("copyFiles error %v, want the one of b.txt", err)
	}
}

func openRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}
