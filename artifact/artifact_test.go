package artifact_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	iofs "io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/artifact"
	"github.com/versatile-sh/shinsoku/port"
)

func write(t *testing.T, root, rel, body string, mode os.FileMode) {
	t.Helper()
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(abs, mode); err != nil {
		t.Fatal(err)
	}
}

func file(path, body string, mode uint32) (port.OutputFile, string) {
	sum := sha256.Sum256([]byte(body))
	return port.OutputFile{Path: path, Digest: hex.EncodeToString(sum[:]), Mode: mode}, body
}

func opener(bodies []string) func(int) (io.ReadCloser, error) {
	return func(i int) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(bodies[i])), nil }
}

func read(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRestoreWritesTheStoredSetAndRemovesTheLeftoversOfTheOutputSet(t *testing.T) {
	root := t.TempDir()
	write(t, root, "dist/a.js", "edited by hand", 0o644)
	write(t, root, "dist/b.js", "leftover", 0o644)
	write(t, root, "src/keep.js", "not an output", 0o644)
	a, abody := file("dist/a.js", "built a", 0o755)
	c, cbody := file("dist/sub/c.js", "built c", 0o644)
	if err := artifact.Restore(root, []string{"dist/**"}, []port.OutputFile{a, c}, opener([]string{abody, cbody})); err != nil {
		t.Fatal(err)
	}
	if read(t, root, "dist/a.js") != "built a" || read(t, root, "dist/sub/c.js") != "built c" {
		t.Fatal("the stored bytes are not on disk")
	}
	if _, err := os.Stat(filepath.Join(root, "dist", "b.js")); !os.IsNotExist(err) {
		t.Fatalf("a leftover of the output set survived: %v", err)
	}
	if read(t, root, "src/keep.js") != "not an output" {
		t.Fatal("a file outside the output set changed")
	}
	if info, _ := os.Stat(filepath.Join(root, "dist", "a.js")); info.Mode().Perm() != restored(0o755) {
		t.Fatalf("mode %v", info.Mode())
	}
	left, _ := filepath.Glob(filepath.Join(root, "dist", ".shinsoku-restore-*"))
	if len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

func TestRestoreTouchesNothingWhenOneStoredFileIsBad(t *testing.T) {
	root := t.TempDir()
	write(t, root, "dist/a.js", "old", 0o644)
	write(t, root, "dist/b.js", "leftover", 0o644)
	a, abody := file("dist/a.js", "new", 0o644)
	c, _ := file("dist/c.js", "expected", 0o644)
	err := artifact.Restore(root, []string{"dist/**"}, []port.OutputFile{a, c}, opener([]string{abody, "tampered"}))
	if err == nil {
		t.Fatal("a stored file that does not match its digest was restored")
	}
	if read(t, root, "dist/a.js") != "old" || read(t, root, "dist/b.js") != "leftover" {
		t.Fatal("a failed restore changed the output set")
	}
	left, _ := filepath.Glob(filepath.Join(root, "dist", ".shinsoku-restore-*"))
	if len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

func TestRestoreRefusesPathsOutsideTheProject(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "dist", "link")); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"dotdot": "../escape.js", "absolute": "/tmp/escape.js", "unclean": "dist/../../escape.js", "through a symlink": "dist/link/escape.js", "not an output": "other/x.js"} {
		f, body := file(path, "x", 0o644)
		globs := []string{"dist/**"}
		if name == "dotdot" || name == "absolute" || name == "unclean" {
			globs = []string{"**"}
		}
		err := artifact.Restore(root, globs, []port.OutputFile{f}, opener([]string{body}))
		if !errors.Is(err, artifact.ErrOutside) {
			t.Errorf("%s: err = %v, want ErrOutside", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "escape.js")); !os.IsNotExist(err) {
		t.Fatal("a file was written outside the project")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "escape.js")); !os.IsNotExist(err) {
		t.Fatal("a file was written above the project")
	}
}

func TestFindRefusesGlobsOutsideTheProjectAndSpecialFiles(t *testing.T) {
	root := t.TempDir()
	if _, err := artifact.Find(root, []string{"../x/**"}); !errors.Is(err, artifact.ErrOutside) {
		t.Fatalf("err = %v", err)
	}
	write(t, root, "dist/a.js", "a", 0o644)
	if err := os.Symlink("a.js", filepath.Join(root, "dist", "link.js")); err != nil {
		t.Fatal(err)
	}
	if _, err := artifact.Find(root, []string{"dist/**"}); err == nil {
		t.Fatal("a symlink in the output set was accepted")
	}
}

func TestUnwrittenNamesTheFileTheRunLeftAsItWas(t *testing.T) {
	root := t.TempDir()
	write(t, root, "dist/old.js", "old", 0o644)
	write(t, root, "dist/rewritten.js", "v1", 0o644)
	found, err := artifact.Find(root, []string{"dist/**"})
	if err != nil {
		t.Fatal(err)
	}
	before := artifact.Snapshot(found)
	write(t, root, "dist/rewritten.js", "v2 longer", 0o644)
	write(t, root, "dist/new.js", "new", 0o644)
	found, _ = artifact.Find(root, []string{"dist/**"})
	err = artifact.Unwritten(found, before)
	if !errors.Is(err, artifact.ErrUnproduced) || !strings.Contains(err.Error(), "dist/old.js") {
		t.Fatalf("err = %v", err)
	}
	write(t, root, "dist/old.js", "rebuilt", 0o644)
	found, _ = artifact.Find(root, []string{"dist/**"})
	if err := artifact.Unwritten(found, before); err != nil {
		t.Fatalf("a rewritten file is a produced one: %v", err)
	}
}

func TestMatchesIsTrueOnlyWhenTheDiskHoldsExactlyTheStoredSet(t *testing.T) {
	a, abody := file("dist/a.js", "built", 0o755)
	c, cbody := file("dist/sub/c.js", "deep", 0o644)
	files := []port.OutputFile{a, c}
	globs := []string{"dist/**"}
	setup := func() string {
		root := t.TempDir()
		write(t, root, "dist/a.js", abody, 0o755)
		write(t, root, "dist/sub/c.js", cbody, 0o644)
		return root
	}
	if !artifact.Matches(setup(), globs, files, opener([]string{abody, cbody})) {
		t.Fatal("an identical set must match")
	}
	cases := map[string]func(root string){
		"same size, other bytes": func(root string) { write(t, root, "dist/a.js", "BUILT", 0o755) },
		"other mode":             func(root string) { write(t, root, "dist/a.js", abody, 0o644) },
		"extra file":             func(root string) { write(t, root, "dist/extra.js", "x", 0o644) },
		"missing file":           func(root string) { _ = os.Remove(filepath.Join(root, "dist", "sub", "c.js")) },
	}
	if runtime.GOOS == "windows" {
		delete(cases, "other mode")
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			root := setup()
			damage(root)
			if artifact.Matches(root, globs, files, opener([]string{abody, cbody})) {
				t.Fatal("a differing set must not match")
			}
		})
	}
}

func TestMatchesIsFalseWhenAStoredFileIsCorrupt(t *testing.T) {
	a, abody := file("dist/a.js", "built", 0o755)
	root := t.TempDir()
	write(t, root, "dist/a.js", abody, 0o755)
	if artifact.Matches(root, []string{"dist/**"}, []port.OutputFile{a}, opener([]string{"tampered"})) {
		t.Fatal("a corrupt stored file must not match")
	}
}

func TestRestoreRefusesAStoredModeBeyondThePermissionBits(t *testing.T) {
	root := t.TempDir()
	write(t, root, "dist/keep.js", "kept", 0o644)
	for name, mode := range map[string]uint32{"setuid": 0o4755, "setgid": 0o2755, "sticky": 0o1755, "type bits": 0o20000644} {
		f, body := file("dist/a.js", "x", mode)
		if err := artifact.Restore(root, []string{"dist/**"}, []port.OutputFile{f}, opener([]string{body})); !errors.Is(err, artifact.ErrMode) {
			t.Errorf("%s: err = %v, want ErrMode", name, err)
		}
		if artifact.Matches(root, []string{"dist/**"}, []port.OutputFile{f}, opener([]string{body})) {
			t.Errorf("%s: a special mode matched", name)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "dist", "a.js")); !os.IsNotExist(err) || read(t, root, "dist/keep.js") != "kept" {
		t.Fatalf("a refused restore changed the disk: %v", err)
	}
}

func TestRestoreRefusesABackslashOrAColonInAStoredPath(t *testing.T) {
	root := t.TempDir()
	for _, p := range []string{`dist/..\..\evil.js`, `dist/a\b.js`, "dist/c:evil.js"} {
		f, body := file(p, "x", 0o644)
		if err := artifact.Restore(root, []string{"dist/**"}, []port.OutputFile{f}, opener([]string{body})); !errors.Is(err, artifact.ErrOutside) {
			t.Errorf("%q: err = %v, want ErrOutside", p, err)
		}
	}
}

func restored(mode os.FileMode) os.FileMode {
	if runtime.GOOS != "windows" {
		return mode
	}
	if mode&0o200 != 0 {
		return 0o666
	}
	return 0o444
}

type stampKey struct {
	abs  string
	size int64
	mod  int64
}

func countingDigester(computed *int) artifact.Digester {
	known := map[stampKey]string{}
	return func(abs string, info iofs.FileInfo, compute func() (string, error)) (string, error) {
		k := stampKey{abs, info.Size(), info.ModTime().UnixNano()}
		if d, ok := known[k]; ok {
			return d, nil
		}
		*computed++
		d, err := compute()
		if err == nil {
			known[k] = d
		}
		return d, err
	}
}

func TestMatchesWithReadsEachFileOnceWhileItsStatHolds(t *testing.T) {
	root, blobs := t.TempDir(), t.TempDir()
	f, body := file("out/a.txt", "built", 0o644)
	write(t, root, f.Path, body, 0o644)
	write(t, blobs, "0", body, 0o644)
	open := func(int) (io.ReadCloser, error) { return os.Open(filepath.Join(blobs, "0")) }
	var computed int
	dg := countingDigester(&computed)
	for range 3 {
		if !artifact.MatchesWith(root, []string{"out/**"}, []port.OutputFile{f}, open, dg) {
			t.Fatal("an intact set must match")
		}
	}
	if computed != 2 {
		t.Fatalf("digests computed = %d, want 2 (one blob, one output) across three checks", computed)
	}
}

func TestMatchesWithHashesAgainWhenTheStatChanges(t *testing.T) {
	root, blobs := t.TempDir(), t.TempDir()
	f, body := file("out/a.txt", "built", 0o644)
	write(t, root, f.Path, body, 0o644)
	write(t, blobs, "0", body, 0o644)
	open := func(int) (io.ReadCloser, error) { return os.Open(filepath.Join(blobs, "0")) }
	var computed int
	dg := countingDigester(&computed)
	if !artifact.MatchesWith(root, []string{"out/**"}, []port.OutputFile{f}, open, dg) {
		t.Fatal("an intact set must match")
	}
	write(t, root, f.Path, "BUILT", 0o644)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(root, "out", "a.txt"), later, later); err != nil {
		t.Fatal(err)
	}
	if artifact.MatchesWith(root, []string{"out/**"}, []port.OutputFile{f}, open, dg) {
		t.Fatal("a rewritten output must not match")
	}
}
