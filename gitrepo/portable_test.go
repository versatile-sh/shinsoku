package gitrepo_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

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
	var native string
	if runtime.GOOS == "linux" {
		g, _ := gitrepo.Repo{Now: time.Now, Environ: os.Environ()}.Head(t.Context(), dir)
		native = g.Tree
	}
	git(t, dir, "config", "core.symlinks", "true")
	if msg := treeError(t, dir); msg != "" {
		t.Fatalf("tree error %q: with symlinks on, a symlink replaced by a plain file is a change git add records", msg)
	}
	if got := treeOf(t, dir); got == "" || native != "" && got != native {
		t.Fatalf("tree %q through git, %q in process: the typechanged tree must hash the same both ways", got, native)
	}
	git(t, dir, "config", "core.symlinks", "false")
	if msg := treeError(t, dir); !strings.Contains(msg, "link is a symlink in git and a plain file on disk") {
		t.Fatalf("tree error %q: a symlink checked out as a plain file must be refused by name", msg)
	}
}

func TestPathsThatDifferOnlyByCaseOnOneFileAreRefused(t *testing.T) {
	dir := committed(t, map[string]string{"a.txt": "same\n"})
	linked := os.Link(filepath.Join(dir, "a.txt"), filepath.Join(dir, "A.txt")) == nil
	sha := git(t, dir, "rev-parse", "HEAD:a.txt")
	git(t, dir, "update-index", "--add", "--cacheinfo", "100644,"+sha+",A.txt")
	if linked {
		git(t, dir, "config", "core.ignorecase", "false")
		if msg := treeError(t, dir); msg != "" || treeOf(t, dir) == "" {
			t.Fatalf("tree error %q: on a case-sensitive checkout two hard-linked names are two entries git hashes", msg)
		}
	}
	git(t, dir, "config", "core.ignorecase", "true")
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
