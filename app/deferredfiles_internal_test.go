package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/versatile-sh/shinsoku/fingerprint"
	"github.com/versatile-sh/shinsoku/port"
)

func TestDependencyOutputsHashOnlyFilesInBothTheOutputsAndTheGlobs(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"ui/dist/a.d.ts", "ui/dist/b.js", "ui/dist/cache/c.d.ts", "ui/src/d.d.ts"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), []byte(f), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d := port.DeferredInput{Mode: port.DeferDependencyOutputs, Globs: []string{"ui/**/*.d.ts"}, From: []string{"ui#build"}, Outputs: []string{"ui/dist/**", "!ui/dist/cache/**"}}
	files, err := deferredFiles(fingerprint.Tree{Root: dir}, d)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		got = append(got, f.Path)
	}
	if !slices.Equal(got, []string{"ui/dist/a.d.ts"}) {
		t.Fatalf("hashed %q, want only ui/dist/a.d.ts", got)
	}
	jit, err := deferredFiles(fingerprint.Tree{Root: dir}, port.DeferredInput{Mode: port.DeferJIT, Globs: []string{"ui/**/*.d.ts"}})
	if err != nil || len(jit) != 3 {
		t.Fatalf("jit hashed %d files (%v), want the 3 the globs match", len(jit), err)
	}
}
