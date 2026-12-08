package gitrepo_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/versatile-sh/shinsoku/gitrepo"
	"github.com/versatile-sh/shinsoku/port"
)

func changedRepo(t *testing.T) string {
	t.Helper()
	dir := committed(t, map[string]string{"packages/a/x.txt": "1", "packages/b/y.txt": "1", "packages/c/z.txt": "1", ".gitignore": "ignored/\n"})
	write(t, dir, map[string]string{"packages/b/y.txt": "2"})
	git(t, dir, "commit", "-aq", "-m", "second")
	return dir
}

func TestChangedListsEveryKindOfChange(t *testing.T) {
	dir := changedRepo(t)
	write(t, dir, map[string]string{"packages/a/x.txt": "staged"})
	git(t, dir, "add", "packages/a/x.txt")
	write(t, dir, map[string]string{"packages/c/z.txt": "unstaged", "packages/new/fresh.txt": "untracked", "ignored/skip.txt": "ignored"})
	got, err := gitrepo.Repo{}.Changed(t.Context(), dir, "HEAD~1", "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"packages/a/x.txt", "packages/b/y.txt", "packages/c/z.txt", "packages/new/fresh.txt"}
	if !slices.Equal(got, want) {
		t.Errorf("changed %v, want %v", got, want)
	}
}

func TestChangedWithAnEndIsCommittedOnly(t *testing.T) {
	dir := changedRepo(t)
	write(t, dir, map[string]string{"packages/c/z.txt": "unstaged", "packages/new/fresh.txt": "untracked"})
	got, err := gitrepo.Repo{}.Changed(t.Context(), dir, "HEAD~1", "HEAD")
	if err != nil || !slices.Equal(got, []string{"packages/b/y.txt"}) {
		t.Errorf("changed %v, %v", got, err)
	}
}

func TestChangedFromTheMergeBaseOfABranch(t *testing.T) {
	dir := changedRepo(t)
	git(t, dir, "switch", "-q", "-c", "feature", "HEAD~1")
	write(t, dir, map[string]string{"packages/a/x.txt": "feature"})
	git(t, dir, "commit", "-aq", "-m", "feature")
	got, err := gitrepo.Repo{}.Changed(t.Context(), dir, "main", "HEAD")
	if err != nil || !slices.Equal(got, []string{"packages/a/x.txt"}) {
		t.Errorf("three-dot range gave %v, %v", got, err)
	}
	got, err = gitrepo.Repo{}.Changed(t.Context(), dir, "main", "")
	if err != nil || !slices.Equal(got, []string{"packages/a/x.txt"}) {
		t.Errorf("open range gave %v, %v", got, err)
	}
}

func TestChangedRenameListsBothPaths(t *testing.T) {
	dir := changedRepo(t)
	if err := os.Rename(filepath.Join(dir, "packages/a/x.txt"), filepath.Join(dir, "packages/c/x.txt")); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "-A")
	got, err := gitrepo.Repo{}.Changed(t.Context(), dir, "HEAD", "")
	if err != nil || !slices.Equal(got, []string{"packages/a/x.txt", "packages/c/x.txt"}) {
		t.Errorf("rename gave %v, %v", got, err)
	}
}

func TestChangedIsRelativeToTheDirectory(t *testing.T) {
	dir := changedRepo(t)
	got, err := gitrepo.Repo{}.Changed(t.Context(), filepath.Join(dir, "packages"), "HEAD~1", "HEAD")
	if err != nil || !slices.Equal(got, []string{"b/y.txt"}) {
		t.Errorf("changed %v, %v", got, err)
	}
}

func TestChangedUnknownRefNamesTheFix(t *testing.T) {
	dir := changedRepo(t)
	_, err := gitrepo.Repo{}.Changed(t.Context(), dir, "nope", "")
	if err == nil || errors.Is(err, port.ErrShallow) {
		t.Fatalf("err %v", err)
	}
}

func TestChangedShallowCloneReportsErrShallow(t *testing.T) {
	src := changedRepo(t)
	first := git(t, src, "rev-parse", "HEAD~1")
	clone := filepath.Join(t.TempDir(), "clone")
	git(t, filepath.Dir(clone), "clone", "-q", "--depth", "1", "file://"+src, clone)
	_, err := gitrepo.Repo{}.Changed(t.Context(), clone, first, "")
	if !errors.Is(err, port.ErrShallow) {
		t.Fatalf("err %v, want ErrShallow", err)
	}
}
