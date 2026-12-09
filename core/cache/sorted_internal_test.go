package cache

import (
	"fmt"
	"slices"
	"testing"
)

func TestKeyHashesSortedInputsWithoutACopy(t *testing.T) {
	files := make([]File, 300)
	for i := range files {
		files[i] = File{Path: fmt.Sprintf("src/f%04d.go", i), Digest: "d"}
	}
	names := []string{"a", "b", "c"}
	if got := canonical(Ingredients{Inputs: files, Always: files[:5]}); &got.Inputs[0] != &files[0] || &got.Always[0] != &files[0] {
		t.Fatal("Key hashes a copy of sorted files")
	}
	if got := canonical(Ingredients{Inherited: names, Modules: names, Units: names}); &got.Inherited[0] != &names[0] || &got.Modules[0] != &names[0] || &got.Units[0] != &names[0] {
		t.Fatal("Key hashes a copy of sorted strings")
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
