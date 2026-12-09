package gitrepo_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/versatile-sh/shinsoku/gitrepo"
)

func ignoreRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{".gitignore": "build/\n*.log\n", "a.go": "package a\n", "keep.log": "tracked\n", "build/out.bin": "x", "x.log": "x"} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-f", ".gitignore", "a.go", "keep.log"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return dir
}

func TestIgnored(t *testing.T) {
	dir := ignoreRepo(t)
	got, err := gitrepo.Repo{}.Ignored(t.Context(), dir, []string{"a.go", "keep.log", "x.log", "build/out.bin", "new.go"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"x.log", "build/out.bin"}; !slices.Equal(got, want) {
		t.Fatalf("ignored %v, want %v", got, want)
	}
	none, err := gitrepo.Repo{}.Ignored(t.Context(), dir, []string{"a.go"})
	if err != nil || len(none) != 0 {
		t.Fatalf("ignored %v, %v; want none", none, err)
	}
}

func TestWorktreeFiles(t *testing.T) {
	dir := ignoreRepo(t)
	nested := filepath.Join(dir, "nested")
	if err := os.MkdirAll(nested, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"nested/in.go": "package nested\n", "nested/extra.go": "package nested\n", "nested/x.log": "x", "new.go": "package n\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	add := exec.CommandContext(t.Context(), "git", "add", "nested/in.go")
	add.Dir = dir
	if out, err := add.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v %s", err, out)
	}
	if err := os.Remove(filepath.Join(dir, "a.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "nested", "in.go")); err != nil {
		t.Fatal(err)
	}
	got, err := gitrepo.Repo{}.WorktreeFiles(t.Context(), dir, ".")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	want := []string{".gitignore", "a.go", "keep.log", "nested/extra.go", "nested/in.go", "new.go"}
	if !slices.Equal(got, want) {
		t.Fatalf("files %v, want %v", got, want)
	}
	sub, err := gitrepo.Repo{}.WorktreeFiles(t.Context(), dir, "nested")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(sub)
	if want := []string{"nested/extra.go", "nested/in.go"}; !slices.Equal(sub, want) {
		t.Fatalf("nested %v, want %v", sub, want)
	}
}

func TestIgnoredTree(t *testing.T) {
	got, err := gitrepo.Repo{}.IgnoredTree(t.Context(), ignoreRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"build/", "x.log"}; !slices.Equal(got, want) {
		t.Fatalf("ignored tree %v, want %v", got, want)
	}
}
