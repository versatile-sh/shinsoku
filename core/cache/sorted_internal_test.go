package cache

import (
	"fmt"
	"slices"
	"testing"
)

func TestSortedInputsAreKeyedWithoutACopy(t *testing.T) {
	files := make([]File, 300)
	for i := range files {
		files[i] = File{Path: fmt.Sprintf("src/f%04d.go", i), Digest: "d"}
	}
	names := []string{"a", "b", "c"}
	if got := sortedFiles(files); &got[0] != &files[0] {
		t.Fatal("sorted files were copied")
	}
	if got := sortedStrings(names); &got[0] != &names[0] {
		t.Fatal("sorted strings were copied")
	}
	if n := testing.AllocsPerRun(50, func() {
		_ = sortedFiles(files)
		_ = sortedStrings(names)
	}); n != 0 {
		t.Fatalf("sorting sorted lists allocated %v times per call", n)
	}
	shuffled := slices.Clone(files)
	slices.Reverse(shuffled)
	kept := slices.Clone(shuffled)
	if got := sortedFiles(shuffled); !slices.Equal(got, files) {
		t.Fatal("unsorted files were not sorted")
	}
	if !slices.Equal(shuffled, kept) {
		t.Fatal("the caller's files were sorted in place")
	}
}
