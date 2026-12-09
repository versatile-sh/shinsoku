package fingerprint_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/fingerprint"
	"github.com/versatile-sh/shinsoku/gitrepo"
	"github.com/versatile-sh/shinsoku/golist"
	"github.com/versatile-sh/shinsoku/port"
)

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func paths(files []cache.File) []string {
	var out []string
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

func TestFilesHashOnlyWhatTheGlobsSelect(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"docs/a.md": "a", "docs/drafts/b.md": "b", "docs/c.txt": "c", "src/x.go": "x", ".gate/runs/r.json": "r", ".git/HEAD": "h"})
	tree := fingerprint.Tree{Root: root}
	globs := []string{"docs/**", "!docs/drafts/**", "**/*.go"}
	first, err := tree.Files(globs)
	if err != nil || !slices.Equal(paths(first), []string{"docs/a.md", "docs/c.txt", "src/x.go"}) {
		t.Fatalf("%v %v", paths(first), err)
	}
	write(t, root, map[string]string{"docs/drafts/b.md": "changed", "other/y.txt": "y", ".gate/runs/r.json": "changed"})
	if again, _ := tree.Files(globs); cache.Key(cache.Ingredients{Inputs: again}) != cache.Key(cache.Ingredients{Inputs: first}) {
		t.Fatal("an unrelated file changed the digests")
	}
	write(t, root, map[string]string{"docs/a.md": "changed"})
	if again, _ := tree.Files(globs); cache.Key(cache.Ingredients{Inputs: again}) == cache.Key(cache.Ingredients{Inputs: first}) {
		t.Fatal("a selected file changed and the digests did not")
	}
}

func TestFilesRefuseWhatLeavesTheProject(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	write(t, outside, map[string]string{"secret.txt": "s"})
	write(t, root, map[string]string{"in/a.txt": "a"})
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "in", "link.txt")); err != nil {
		t.Fatal(err)
	}
	tree := fingerprint.Tree{Root: root}
	if _, err := tree.Files([]string{"../x/**"}); !errors.Is(err, fingerprint.ErrUnhashable) || !strings.Contains(err.Error(), "outside the project") {
		t.Fatalf("parent pattern: %v", err)
	}
	if _, err := tree.Files([]string{"in/**"}); !errors.Is(err, fingerprint.ErrUnhashable) || !strings.Contains(err.Error(), "links outside the project") {
		t.Fatalf("symlink: %v", err)
	}
	if os.Getuid() == 0 || runtime.GOOS == "windows" {
		return
	}
	if err := os.Chmod(filepath.Join(root, "in", "a.txt"), 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := tree.Files([]string{"in/a.txt"}); !errors.Is(err, fingerprint.ErrUnhashable) {
		t.Fatalf("unreadable: %v", err)
	}
}

func TestAnIsolatedStepSeesOnlyTrackedFiles(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"src/a.go": "a", "src/gen.go": "generated, ignored"})
	got, err := fingerprint.Tree{Root: root, Tracked: map[string]string{"src/a.go": "100644 blob 1111"}}.Files([]string{"src/**"})
	if err != nil || !slices.Equal(paths(got), []string{"src/a.go"}) {
		t.Fatalf("%v %v", paths(got), err)
	}
	pkgs := []golist.Package{{ImportPath: "m/src", Dir: filepath.Join(root, "src"), GoFiles: []string{"a.go", "gen.go"}, Module: &golist.Module{Main: true}}}
	if _, _, err := (fingerprint.Tree{Root: root, Tracked: map[string]string{"src/a.go": "100644 blob 1111"}}).Go("", pkgs); !errors.Is(err, fingerprint.ErrUnhashable) {
		t.Fatalf("an untracked Go file of an isolated step: %v", err)
	}
}

func TestAnIsolatedStepKeysATrackedFileByItsHeadObjectNotItsBytes(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"src/a.go": "a"})
	digest := func(id string) string {
		t.Helper()
		got, err := fingerprint.Tree{Root: root, Tracked: map[string]string{"src/a.go": id}}.Files([]string{"src/**"})
		if err != nil || len(got) != 1 {
			t.Fatalf("%v %v", got, err)
		}
		return got[0].Digest
	}
	before := digest("100644 blob 1111")
	write(t, root, map[string]string{"src/a.go": "b"})
	if after := digest("100644 blob 1111"); after != before {
		t.Fatal("an edit git did not see changed the key of an isolated step, which runs HEAD")
	}
	if digest("100644 blob 2222") == before || digest("100755 blob 1111") == before {
		t.Fatal("a new HEAD object or mode kept the key of an isolated step")
	}
}

func TestAnIsolatedStepKeysASymlinkByItsTextAndTheHeadObjectOfItsTarget(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	write(t, root, map[string]string{"fixtures/data.json": "1"})
	write(t, outside, map[string]string{"cfg.json": "x"})
	for link, target := range map[string]string{"a/data.json": filepath.FromSlash("../fixtures/data.json"), "b/cfg.json": filepath.Join(outside, "cfg.json")} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, filepath.FromSlash(link))), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(root, filepath.FromSlash(link))); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("this Windows account cannot make a symlink: %v", err)
			}
			t.Fatal(err)
		}
	}
	key := func(tracked map[string]string, glob string) (string, error) {
		t.Helper()
		got, err := fingerprint.Tree{Root: root, Tracked: tracked}.Files([]string{glob})
		if err != nil || len(got) != 1 {
			return "", fmt.Errorf("%v: %w", got, err)
		}
		return got[0].Digest, nil
	}
	linkID, _ := gitrepo.LinkObject("../fixtures/data.json", 40)
	head := map[string]string{"a/data.json": "120000 blob " + linkID, "b/cfg.json": "120000 blob 6666", "fixtures/data.json": "100644 blob 1111"}
	before, err := key(head, "a/**")
	if err != nil {
		t.Fatal(err)
	}
	head["a/data.json"] = "120000 blob 5555"
	if _, err := key(head, "a/**"); !errors.Is(err, fingerprint.ErrUnhashable) || !strings.Contains(err.Error(), "not its link in HEAD") {
		t.Fatalf("a symlink whose link differs from HEAD: %v", err)
	}
	head["a/data.json"] = "120000 blob " + linkID
	head["fixtures/data.json"] = "120000 blob " + linkID
	if _, err := key(head, "fixtures/**"); !errors.Is(err, fingerprint.ErrUnhashable) || !strings.Contains(err.Error(), "not on disk") {
		t.Fatalf("a symlink in HEAD that is a plain file on disk: %v", err)
	}
	head["fixtures/data.json"] = "100644 blob 1111"
	head["a/data.json"] = "100644 blob 3333"
	plain := t.TempDir()
	write(t, plain, map[string]string{"a/data.json": "other"})
	want, err := fingerprint.Tree{Root: plain, Tracked: map[string]string{"a/data.json": "100644 blob 3333"}}.Files([]string{"a/**"})
	if got, gerr := key(head, "a/**"); err != nil || gerr != nil || len(want) != 1 || got != want[0].Digest {
		t.Fatalf("a regular file in HEAD that is a symlink on disk keyed %s, want the HEAD key %v: %v %v", got, want, err, gerr)
	}
	head["a/data.json"] = "120000 blob " + linkID
	head["fixtures/data.json"] = "100644 blob 2222"
	if after, err := key(head, "a/**"); err != nil || after == before {
		t.Fatalf("a committed edit of a symlink's target kept the key of an isolated step: %s %v", after, err)
	}
	delete(head, "fixtures/data.json")
	if _, err := key(head, "a/**"); !errors.Is(err, fingerprint.ErrUnhashable) || !strings.Contains(err.Error(), "not in HEAD") {
		t.Fatalf("a symlink to a file not in HEAD: %v", err)
	}
	if _, err := key(head, "b/**"); !errors.Is(err, fingerprint.ErrUnhashable) || !strings.Contains(err.Error(), "links outside the project") {
		t.Fatalf("a symlink that leaves the project: %v", err)
	}
}

func TestGoHashesLocalPackagesTestdataAndModuleFilesAndNamesVersionedModules(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"go.mod": "module m\n", "go.sum": "", "a/a.go": "package a", "a/a_test.go": "package a", "a/testdata/in.txt": "in",
		"b/b.go": "package b", "unrelated/u.go": "package u",
	})
	pkgs := []golist.Package{
		{ImportPath: "fmt", Standard: true},
		{ImportPath: "m/a", Dir: filepath.Join(root, "a"), GoFiles: []string{"a.go"}, TestGoFiles: []string{"a_test.go"}, Module: &golist.Module{Main: true, GoMod: filepath.Join(root, "go.mod")}},
		{ImportPath: "m/a.test", Name: "main", Dir: filepath.Join(root, "a"), GoFiles: []string{"_testmain.go"}},
		{ImportPath: "x/y", Dir: "/mod/x/y", GoFiles: []string{"y.go"}, Module: &golist.Module{Path: "x", Version: "v1.2.3"}},
	}
	files, modules, err := fingerprint.Tree{Root: root}.Go("a", pkgs)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a/a.go", "a/a_test.go", "a/testdata/in.txt", "go.mod", "go.sum"}; !slices.Equal(paths(files), want) || !slices.Equal(modules, []string{"x@v1.2.3"}) {
		t.Fatalf("files %v modules %v", paths(files), modules)
	}
	pkgs = append(pkgs, golist.Package{ImportPath: "m/gone", Dir: filepath.Join(root, "gone"), GoFiles: []string{"gone.go"}})
	if _, _, err := (fingerprint.Tree{Root: root}).Go("", pkgs); !errors.Is(err, fingerprint.ErrUnhashable) {
		t.Fatalf("a listed file that cannot be read: %v", err)
	}
}

func TestGoFindsTheModuleFilesAboveTheTaskWhenTheRootIsASymlink(t *testing.T) {
	target := t.TempDir()
	write(t, target, map[string]string{"go.mod": "module m\n", "go.sum": "", "a/a.go": "package a"})
	root := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, root); err != nil {
		t.Fatal(err)
	}
	pkgs := []golist.Package{{ImportPath: "m/a", Dir: filepath.Join(target, "a"), GoFiles: []string{"a.go"}, Module: &golist.Module{Main: true, GoMod: filepath.Join(target, "go.mod")}}}
	files, _, err := fingerprint.Tree{Root: root}.Go("a", pkgs)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a/a.go", "go.mod", "go.sum"}; !slices.Equal(paths(files), want) {
		t.Fatalf("files %v, want %v", paths(files), want)
	}
}

func TestInheritedDropsWhatTheStepSetsTheVolatileAndTheIgnored(t *testing.T) {
	environ := []string{"PATH=/bin", "TERM=xterm", "TERM_PROGRAM=x", "SHLVL=2", "CI_RUN=42", "GOFLAGS=-tags=x", "STEP=outer", "INJECT_FAIL=1", "TURBO_HASH=abc", "TURBO_IS_TUI=true"}
	got := fingerprint.Inherited(environ, map[string]string{"STEP": "inner"}, []string{"CI_*"})
	if want := []string{"GOFLAGS=-tags=x", "INJECT_FAIL=1", "PATH=/bin"}; !slices.Equal(got, want) {
		t.Fatalf("%v", got)
	}
}

func TestDefinitionChangesWithTheStepAndOnlyWithIt(t *testing.T) {
	a := port.Step{ID: "t", Run: []string{"go test ./..."}, Inputs: []string{"**/*.go"}}
	b := a
	b.Timeout = 5
	c := a
	c.OutputsSet = true
	same := a
	same.Run = []string{"go test ./..."}
	if fingerprint.Definition(a) != fingerprint.Definition(same) || fingerprint.Definition(a) == fingerprint.Definition(b) || fingerprint.Definition(a) == fingerprint.Definition(c) {
		t.Fatal("definition digests")
	}
}

func TestDefaultInputsChangeTheDefinitionOnlyWhenSet(t *testing.T) {
	base := port.Step{ID: "t", Run: []string{"echo"}}
	off := base
	on := base
	on.DefaultInputs = true
	if fingerprint.Definition(base) != fingerprint.Definition(off) || fingerprint.Definition(base) == "" || fingerprint.Definition(base) == fingerprint.Definition(on) {
		t.Fatal("default inputs must stay out of the definition until the step uses them")
	}
}

func TestAMemoReadsEachFileOnceForEveryStepOfARun(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"src/a.go": "a", "src/b.go": "b"})
	memo := fingerprint.NewMemo(time.Now(), nil)
	tree := fingerprint.Tree{Root: root, Memo: memo}
	first, err := tree.Files([]string{"src/**"})
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, map[string]string{"src/a.go": "edited", "src/c.go": "c"})
	second, err := tree.Files([]string{"src/*.go"})
	if err != nil || !slices.Equal(paths(second), []string{"src/a.go", "src/b.go"}) || second[0].Digest != first[0].Digest {
		t.Fatalf("%v %v: a second step of the same run must reuse the folder walk and the digests", second, err)
	}
}

func TestWithoutAMemoEveryReadSeesTheDiskAsItIsNow(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"src/a.go": "a"})
	tree := fingerprint.Tree{Root: root}
	first, _ := tree.Files([]string{"src/**"})
	write(t, root, map[string]string{"src/a.go": "edited", "src/c.go": "c"})
	second, err := tree.Files([]string{"src/**"})
	if err != nil || len(second) != 2 || second[0].Digest == first[0].Digest {
		t.Fatalf("%v %v: an edit and a new file must show without a memo", second, err)
	}
}

func TestHashingManyFilesAllocatesNoBufferPerFile(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{}
	for i := range 200 {
		files[fmt.Sprintf("src/f%03d.go", i)] = strings.Repeat("x", 1000+i)
	}
	write(t, root, files)
	tree := fingerprint.Tree{Root: root}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got, err := tree.Files([]string{"src/**"})
	runtime.ReadMemStats(&after)
	if err != nil || len(got) != 200 {
		t.Fatalf("%d files, %v", len(got), err)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 1<<20 {
		t.Fatalf("hashing 200 small files allocated %d bytes: a read buffer per file is back", used)
	}
}

func TestADefinitionWithoutDeferredInputsKeepsItsDigest(t *testing.T) {
	s := port.Step{ID: "t", Run: []string{"echo"}, Inputs: []string{"src/**"}}
	empty := s
	empty.Deferred = []port.DeferredInput{}
	jit := s
	jit.Deferred = []port.DeferredInput{{Mode: port.DeferJIT, Globs: []string{"gen/**"}}}
	if fingerprint.Definition(s) != fingerprint.Definition(empty) {
		t.Fatal("an empty deferred list changed the definition digest, so every key would move")
	}
	if fingerprint.Definition(s) == fingerprint.Definition(jit) {
		t.Fatal("a jit input did not change the definition digest")
	}
}
