package fingerprint_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/fingerprint"
)

func TestAMemoIsUnchangedOnlyWhileNothingItReadIsNewerThanTheRacyMargin(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("change times are read on Linux, macOS and Windows only; elsewhere a memo is never trusted")
	}
	files := map[string]string{"src/a.go": "a", "src/deep/b.go": "b", "other/c.go": "c"}
	changes := map[string]map[string]string{
		"nothing":                nil,
		"an edited file":         {"src/a.go": "edited"},
		"a new file in a folder": {"src/deep/new.go": "n"},
		"a folder that appears":  {"missing/x.go": "x"},
		"a file it never read":   {"other/c.go": "edited"},
	}
	roots := map[string]string{}
	for name := range changes {
		roots[name] = t.TempDir()
		write(t, roots[name], files)
	}
	time.Sleep(2100 * time.Millisecond)
	for name, change := range changes {
		memo := fingerprint.NewMemo(time.Now(), nil)
		if _, err := (fingerprint.Tree{Root: roots[name], Memo: memo}).Files([]string{"src/**", "missing/**"}); err != nil {
			t.Fatal(err)
		}
		write(t, roots[name], change)
		want := name == "nothing" || name == "a file it never read"
		if got := memo.Unchanged(); got != want {
			t.Errorf("%s after the read: Unchanged is %v, want %v", name, got, want)
		}
	}
}

func TestAMemoOfFilesChangedWithinTheRacyMarginIsNeverTrusted(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"src/a.go": "a"})
	memo := fingerprint.NewMemo(time.Now(), nil)
	if _, err := (fingerprint.Tree{Root: root, Memo: memo}).Files([]string{"src/**"}); err != nil {
		t.Fatal(err)
	}
	if memo.Unchanged() {
		t.Fatal("a file written less than 2 seconds before the read may change again within the same timestamp")
	}
}

func TestAMemoTrustsAFolderChangedWithinTheRacyMarginWhileItListsTheSameEntries(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("change times are read on Linux, macOS and Windows only; elsewhere a memo is never trusted")
	}
	root, spare := t.TempDir(), t.TempDir()
	write(t, root, map[string]string{"src/a.go": "a", "src/gen": "not an input", "mise.local.toml": "m"})
	write(t, spare, map[string]string{
		"src/a.go": "swapped", "src/gen/b.go": "b2", "gen/b.go": "b", "older/a.go": "older",
		"twin/src/a.go": "twin", "twin/src/gen": "not an input", "twin/mise.local.toml": "m",
	})
	time.Sleep(2100 * time.Millisecond)
	scratch := filepath.Join(root, "scratch")
	if err := os.WriteFile(scratch, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(scratch); err != nil {
		t.Fatal(err)
	}
	plan := func() *fingerprint.Memo {
		t.Helper()
		memo := fingerprint.NewMemo(time.Now(), nil)
		if _, err := (fingerprint.Tree{Root: root, Memo: memo}).Files([]string{"src/**/*.go", "mise.*.toml", "missing/**"}); err != nil {
			t.Fatal(err)
		}
		return memo
	}
	if !plan().Unchanged() {
		t.Fatal("a folder whose entries are the same was distrusted because it changed within 2 seconds, so the run plans its keys twice")
	}
	memo := plan()
	if err := os.Rename(root, filepath.Join(spare, "root")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(spare, "twin"), root); err != nil {
		t.Fatal(err)
	}
	if memo.Unchanged() {
		t.Fatal("a project folder swapped for another with the same entries was not seen")
	}
	memo = plan()
	if err := os.Rename(filepath.Join(spare, "older", "a.go"), filepath.Join(root, "src", "a.go")); err != nil {
		t.Fatal(err)
	}
	if memo.Unchanged() {
		t.Fatal("an older file renamed over an input of a trusted folder was not seen")
	}
	memo = plan()
	write(t, root, map[string]string{"other.txt": "o"})
	if memo.Unchanged() {
		t.Fatal("a new entry in a walked folder was not seen")
	}
	memo = plan()
	write(t, root, map[string]string{"missing/x.go": "x"})
	if memo.Unchanged() {
		t.Fatal("a path that was absent and appeared was not seen")
	}
	memo = plan()
	if err := os.Remove(filepath.Join(root, "src", "gen")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(spare, "gen"), filepath.Join(root, "src", "gen")); err != nil {
		t.Fatal(err)
	}
	if memo.Unchanged() {
		t.Fatal("a file replaced by a folder of the same name was not seen")
	}
	memo = plan()
	if err := os.Rename(filepath.Join(root, "src"), filepath.Join(spare, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(spare, "src"), filepath.Join(root, "src")); err != nil {
		t.Fatal(err)
	}
	if memo.Unchanged() {
		t.Fatal("a folder swapped for another with the same entries was not seen")
	}
}

func TestASecondReadOfTheSameFilesInOneRunAllocatesAtMostTwicePerFile(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{}
	for i := range 150 {
		files[fmt.Sprintf("src/d%d/f%d.txt", i%10, i)] = "x"
	}
	write(t, root, files)
	tree := fingerprint.Tree{Root: root, Memo: fingerprint.NewMemo(time.Now(), nil)}
	globs := []string{"src/**"}
	if got, err := tree.Files(globs); err != nil || len(got) != len(files) {
		t.Fatalf("%d files, %v", len(got), err)
	}
	if allocs := testing.AllocsPerRun(5, func() { _, _ = tree.Files(globs) }); allocs > float64(2*len(files)) {
		t.Fatalf("a second read of %d files allocated %.0f times", len(files), allocs)
	}
}

func TestPathsStatsEachPathOncePerRunWhateverTheStepCount(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"a.txt": "a", "b.txt": "b", "dir/c.txt": "c"})
	memo := fingerprint.NewMemo(time.Now(), nil)
	tree := fingerprint.Tree{Root: root, Memo: memo}
	rels := []string{"a.txt", "b.txt", "dir", "missing.txt"}
	var want []string
	for step := range 50 {
		got, err := tree.Paths(rels)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 {
			t.Fatalf("step %d: %d files, want 2", step, len(got))
		}
		if want == nil {
			want = []string{got[0].Digest, got[1].Digest}
		} else if got[0].Digest != want[0] || got[1].Digest != want[1] {
			t.Fatalf("step %d: digests changed between steps", step)
		}
	}
	if n := memo.Statted(); n != len(rels) {
		t.Fatalf("%d paths read from disk across 50 steps, want %d", n, len(rels))
	}
}
