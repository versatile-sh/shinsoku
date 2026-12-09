package app

import (
	"slices"
	"testing"
)

func TestIgnoredByMatchesFilesAndWhollyIgnoredDirectories(t *testing.T) {
	tree := []string{"packages/a/dist/", "packages/a/src/gen.js", "out/"}
	rels := []string{
		"packages/a/dist/m0.js",
		"packages/a/dist/deep/m1.js",
		"packages/a/src/gen.js",
		"packages/a/src/m0.js",
		"packages/a/distx/m0.js",
		"packages/b/dist/m0.js",
		"out/x.js",
	}
	want := []string{"packages/a/dist/m0.js", "packages/a/dist/deep/m1.js", "packages/a/src/gen.js", "out/x.js"}
	if got := ignoredBy(tree, rels); !slices.Equal(got, want) {
		t.Fatalf("ignoredBy = %v, want %v", got, want)
	}
}
