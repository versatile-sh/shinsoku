package fingerprint

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func digestsFixture(t *testing.T) (root, file, store string) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("the stat a digest is kept under is read on Linux and Windows only")
	}
	root = t.TempDir()
	file = filepath.Join(root, "a.go")
	if err := os.WriteFile(file, []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, file, filepath.Join(root, ".shinsoku", "cache", "digests")
}

func later() time.Time {
	return time.Now().Add(3 * time.Second)
}

func runOnce(t *testing.T, root, store string, start time.Time) (string, int) {
	t.Helper()
	disk := OpenDigests(store, root)
	m := NewMemo(start, disk)
	f, err := Tree{Root: root, Memo: m}.file("a.go")
	if err != nil {
		t.Fatal(err)
	}
	if err := disk.Save(); err != nil {
		t.Fatal(err)
	}
	return f.Digest, m.hashed
}

func TestAFileUnchangedSinceTheLastRunIsNotReadAgain(t *testing.T) {
	root, _, store := digestsFixture(t)
	first, hashed := runOnce(t, root, store, later())
	if hashed != 1 {
		t.Fatalf("the first run hashed %d files, want 1", hashed)
	}
	second, hashed := runOnce(t, root, store, later())
	if hashed != 0 || second != first {
		t.Fatalf("the second run hashed %d files (want 0) and got %s (want %s)", hashed, second, first)
	}
}

func TestAnEditThatKeepsTheSizeAndTheModifiedTimeIsReadAgain(t *testing.T) {
	root, file, store := digestsFixture(t)
	first, _ := runOnce(t, root, store, later())
	editKeepingSizeAndTime(t, file, "package b\n")
	second, hashed := runOnce(t, root, store, later())
	if hashed != 1 || second == first {
		t.Fatalf("an edited file hashed %d times and kept the digest %s: a stale result could be served", hashed, second)
	}
	if third, hashed := runOnce(t, root, store, later()); hashed != 0 || third != second {
		t.Fatalf("after the edit was kept, a run hashed %d files and got %s, want 0 and %s", hashed, third, second)
	}
}

func TestAFileReplacedByAnotherWithTheSameStatTimesIsReadAgain(t *testing.T) {
	root, file, store := digestsFixture(t)
	first, _ := runOnce(t, root, store, later())
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(root, "b.tmp")
	if err := os.WriteFile(other, []byte("package c\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(other, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, file); err != nil {
		t.Fatal(err)
	}
	if second, hashed := runOnce(t, root, store, later()); hashed != 1 || second == first {
		t.Fatalf("a replaced file hashed %d times and kept the digest %s", hashed, second)
	}
}

func TestAFileWithinTheRacyMarginIsNeverKept(t *testing.T) {
	root, _, store := digestsFixture(t)
	runOnce(t, root, store, time.Now())
	if _, hashed := runOnce(t, root, store, time.Now()); hashed != 1 {
		t.Fatalf("a file changed within 2 seconds of the run was reused (%d hashed), though a same-tick edit cannot be seen", hashed)
	}
}

func TestACorruptOrForeignStoreIsIgnored(t *testing.T) {
	root, _, store := digestsFixture(t)
	want, _ := runOnce(t, root, store, later())
	data, err := os.ReadFile(store)
	if err != nil {
		t.Fatal(err)
	}
	flipped := append([]byte(nil), data...)
	flipped[len(flipped)/2] ^= 0xff
	foreign := encodeDigests(map[string]stored{"\x00" + filepath.Join(root, "a.go"): {digest: "x"}}, "/elsewhere")
	for name, bad := range map[string][]byte{"flipped": flipped, "truncated": data[:len(data)-3], "foreign": foreign, "empty": nil} {
		if err := os.WriteFile(store, bad, 0o600); err != nil {
			t.Fatal(err)
		}
		if got, hashed := runOnce(t, root, store, later()); hashed != 1 || got != want {
			t.Fatalf("%s: hashed %d and got %s, want 1 and %s", name, hashed, got, want)
		}
	}
}

func TestEveryDigestSurvivesTheRoundTrip(t *testing.T) {
	in := map[string]stored{
		"\x00/r/a":            {digest: "d1", at: stamp{dev: 1 << 40, ino: 7, mode: 0o100644, size: 0, mtime: -5, ctime: 1<<62 + 3}},
		"symlink:x\n\x00/r/b": {digest: "d2", at: stamp{size: 1 << 33}},
	}
	out, ok := decodeDigests(encodeDigests(in, "/r"), "/r")
	if !ok || len(out) != len(in) {
		t.Fatalf("decoded %v (%v)", out, ok)
	}
	for k, v := range in {
		if out[k] != v {
			t.Fatalf("%q: got %+v, want %+v", k, out[k], v)
		}
	}
}

func editKeepingSizeAndTime(t *testing.T, file, content string) {
	t.Helper()
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	old, _ := stampOf(file, info)
	stop := time.Now().Add(30 * time.Second)
	for {
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
		now, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		if at, _ := stampOf(file, now); at != old {
			return
		}
		if time.Now().After(stop) {
			t.Fatal("the edit never changed the file's change time, so no stat could tell it apart")
		}
		time.Sleep(time.Millisecond)
	}
}
