package gitrepo_test

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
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

func TestFilesAtReadsACommitRelativeToTheDirectory(t *testing.T) {
	dir := changedRepo(t)
	repo := gitrepo.Repo{}
	base, err := repo.MergeBase(t.Context(), dir, "HEAD~1", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, map[string]string{"packages/b/y.txt": "worktree"})
	fsys, err := repo.FilesAt(t.Context(), filepath.Join(dir, "packages"), base, []string{"b/y.txt", "a/x.txt", "a", "new/missing.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.ReadFile(fsys, "a"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a folder read as a file: %v", err)
	}
	if _, err := fs.ReadFile(fsys, "c/z.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file not asked for: %v, want fs.ErrNotExist", err)
	}
	if data, err := fs.ReadFile(fsys, "b/y.txt"); err != nil || string(data) != "1" {
		t.Errorf("b/y.txt at base: %q, %v", data, err)
	}
	if info, err := fs.Stat(fsys, "a/x.txt"); err != nil || info.Size() != 1 || info.IsDir() {
		t.Errorf("stat a/x.txt: %v, %v", info, err)
	}
	if _, err := fs.ReadFile(fsys, "new/missing.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: %v, want fs.ErrNotExist", err)
	}
}

func countingGit(t *testing.T) string {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func TestFilesAtReadsARevisionInOneGitProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the git shim is a shell script, which Windows does not run as git")
	}
	dir := changedRepo(t)
	log := countingGit(t)
	names := []string{"packages/a/x.txt", "packages/b/y.txt", "packages/c/z.txt", "packages/new/missing.txt"}
	fsys, err := gitrepo.Repo{}.FilesAt(t.Context(), dir, "HEAD", names)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names[:3] {
		if _, err := fs.ReadFile(fsys, n); err != nil {
			t.Errorf("%s: %v", n, err)
		}
	}
	data, _ := os.ReadFile(log)
	if calls := strings.Count(string(data), "\n"); calls != 1 {
		t.Errorf("%d git processes for %d files, want 1:\n%s", calls, len(names), data)
	}
}
