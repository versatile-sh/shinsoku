package fingerprint_test

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/fingerprint"
)

func TestAMemoIsUnchangedOnlyWhileNothingItReadIsNewerThanTheRacyMargin(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("change times are read on Linux and macOS only; elsewhere a memo is never trusted")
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

func TestASecondReadOfTheSameFilesInOneRunAllocatesLessThanTwicePerFile(t *testing.T) {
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
