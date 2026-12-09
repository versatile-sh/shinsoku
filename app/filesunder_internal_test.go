package app

import (
	"fmt"
	"slices"
	"testing"
)

func TestFilesUnderTakesThePackageFilesOfASortedList(t *testing.T) {
	sorted := []string{".github/ci.yml", "package.json", "packages/p1", "packages/p1-x/a.js", "packages/p1/a.js", "packages/p1/src/b.js", "packages/p10/a.js"}
	cases := []struct {
		dir  string
		want []string
	}{
		{"packages/p1", []string{"packages/p1/a.js", "packages/p1/src/b.js", "packages/p1"}},
		{"packages/p10", []string{"packages/p10/a.js"}},
		{"packages/p2", []string{}},
		{"", sorted},
		{".", sorted},
	}
	for _, c := range cases {
		if got := filesUnder(sorted, c.dir); !slices.Equal(got, c.want) {
			t.Errorf("filesUnder(%q) = %v, want %v", c.dir, got, c.want)
		}
	}
}

func TestFilesUnderAllocatesNothingPerListedFile(t *testing.T) {
	var sorted []string
	for p := range 300 {
		for f := range 30 {
			sorted = append(sorted, fmt.Sprintf("packages/p%03d/src/m%02d.js", p, f))
		}
	}
	slices.Sort(sorted)
	var got []string
	allocs := testing.AllocsPerRun(20, func() { got = filesUnder(sorted, "packages/p150") })
	if allocs > 1 || len(got) != 30 {
		t.Fatalf("filesUnder over 9000 files took %v allocations and found %d files, want at most 1 and 30", allocs, len(got))
	}
}
