package gitrepo_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/gitrepo"
)

const portableTree = "c61268c3a6b686e9767e58a5966b555f7f56e7c1"

func treeError(t *testing.T, dir string) string {
	t.Helper()
	g, ok := gitrepo.Repo{}.Head(t.Context(), dir)
	if !ok {
		t.Fatalf("%s is not a repository", dir)
	}
	return g.TreeError
}

func TestAnEditedTreeHasTheSameHashOnEveryOperatingSystem(t *testing.T) {
	dir := committed(t, map[string]string{"README.md": "# fixture\n", "src/a.txt": "alpha\n", "src/deep/b.go": "package deep\n"})
	write(t, dir, map[string]string{"src/a.txt": "alpha\nbeta\n", "src/new.txt": "new\n"})
	if got := treeOf(t, dir); got != portableTree {
		t.Fatalf("tree %s, want %s on every operating system", got, portableTree)
	}
}

func TestASymlinkCheckedOutAsAPlainFileIsRefused(t *testing.T) {
	dir := committed(t, map[string]string{"target.txt": "t\n"})
	link := filepath.Join(dir, "link")
	if err := os.Symlink("target.txt", link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("this Windows account cannot make a symlink: %v", err)
		}
		t.Fatal(err)
	}
	git(t, dir, "-c", "core.symlinks=true", "add", "link")
	git(t, dir, "commit", "-q", "-m", "link")
	if msg := treeError(t, dir); msg != "" {
		t.Fatalf("a real symlink is refused: %s", msg)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	write(t, dir, map[string]string{"link": "target.txt"})
	if msg := treeError(t, dir); !strings.Contains(msg, "link is a symlink in git and a plain file on disk") {
		t.Fatalf("tree error %q: a symlink checked out as a plain file must be refused by name", msg)
	}
}

func TestPathsThatDifferOnlyByCaseOnOneFileAreRefused(t *testing.T) {
	dir := committed(t, map[string]string{"a.txt": "same\n"})
	_ = os.Link(filepath.Join(dir, "a.txt"), filepath.Join(dir, "A.txt"))
	sha := git(t, dir, "rev-parse", "HEAD:a.txt")
	git(t, dir, "update-index", "--add", "--cacheinfo", "100644,"+sha+",A.txt")
	if msg := treeError(t, dir); !strings.Contains(msg, "A.txt and a.txt differ only by case") {
		t.Fatalf("tree error %q: two index paths that are one file on disk must be refused", msg)
	}
}

func TestPathsThatDifferOnlyByCaseOnTwoFilesAreHashed(t *testing.T) {
	dir := committed(t, map[string]string{"a.txt": "lower\n"})
	write(t, dir, map[string]string{"A.txt": "upper\n"})
	if data, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(data) != "lower\n" {
		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			t.Skip("this file system folds case")
		}
		t.Fatalf("a.txt reads %q, %v after A.txt was written", data, err)
	}
	git(t, dir, "add", "A.txt")
	git(t, dir, "commit", "-q", "-m", "upper")
	if msg := treeError(t, dir); msg != "" || treeOf(t, dir) == "" {
		t.Fatalf("tree error %q: two real files must be hashed", msg)
	}
}
