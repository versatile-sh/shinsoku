package daemon

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func tree(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"a.txt", "src/b.go", "src/deep/c.go", ".git/HEAD", ".git/refs/heads/main", ".git/objects/ab/cd", ".shinsoku/runs/x/report.json", ".vtc/x"} {
		write(t, filepath.Join(root, f), "1")
	}
	return root
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func watching(t *testing.T, root string) *watcher {
	t.Helper()
	w, err := newWatcher(root, 1000, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	w.quiet = 0
	t.Cleanup(w.close)
	return w
}

func known(t *testing.T, w *watcher) Token {
	t.Helper()
	a := w.answer()
	if !a.Known {
		t.Fatalf("answer is unknown: %s", a.Reason)
	}
	return a.Token
}

func TestEveryChangeUnderTheTreeMovesTheToken(t *testing.T) {
	cases := map[string]func(t *testing.T, root string){
		"edit": func(t *testing.T, root string) {
			t.Helper()
			write(t, filepath.Join(root, "a.txt"), "2")
		},
		"create": func(t *testing.T, root string) {
			t.Helper()
			write(t, filepath.Join(root, "src/new.go"), "x")
		},
		"delete": func(t *testing.T, root string) {
			t.Helper()
			must(t, os.Remove(filepath.Join(root, "src/deep/c.go")))
		},
		"rename": func(t *testing.T, root string) {
			t.Helper()
			must(t, os.Rename(filepath.Join(root, "a.txt"), filepath.Join(root, "z.txt")))
		},
		"chmod": func(t *testing.T, root string) {
			t.Helper()
			must(t, os.Chmod(filepath.Join(root, "a.txt"), 0o755))
		},
		"symlink retarget inside": func(t *testing.T, root string) {
			t.Helper()
			must(t, os.Symlink("a.txt", filepath.Join(root, "l.tmp")))
			must(t, os.Rename(filepath.Join(root, "l.tmp"), filepath.Join(root, "src/b.go")))
		},
		"deep edit": func(t *testing.T, root string) {
			t.Helper()
			write(t, filepath.Join(root, "src/deep/c.go"), "2")
		},
		"git ref": func(t *testing.T, root string) {
			t.Helper()
			write(t, filepath.Join(root, ".git/refs/heads/main"), "2")
		},
		"git head": func(t *testing.T, root string) {
			t.Helper()
			write(t, filepath.Join(root, ".git/HEAD"), "2")
		},
		"ignored folder": func(t *testing.T, root string) {
			t.Helper()
			write(t, filepath.Join(root, "node_modules/x/y.js"), "2")
		},
		"truncate": func(t *testing.T, root string) {
			t.Helper()
			must(t, os.Truncate(filepath.Join(root, "a.txt"), 0))
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			root := tree(t)
			w := watching(t, root)
			before := known(t, w)
			mutate(t, root)
			a := w.answer()
			if a.Known && a.Token == before {
				t.Fatalf("the token did not move after %s", name)
			}
		})
	}
}

func TestStateFoldersAndGitObjectsDoNotMoveTheToken(t *testing.T) {
	root := tree(t)
	w := watching(t, root)
	before := known(t, w)
	write(t, filepath.Join(root, ".shinsoku/runs/y/report.json"), "2")
	write(t, filepath.Join(root, ".shinsoku/cache/ledger.jsonl"), "2")
	write(t, filepath.Join(root, ".vtc/y"), "2")
	write(t, filepath.Join(root, ".git/objects/ab/ef"), "2")
	if after := known(t, w); after != before {
		t.Fatalf("token moved from %v to %v on writes the key never reads", before, after)
	}
}

func TestAFolderBuiltOutsideAndMovedInIsWatched(t *testing.T) {
	root := tree(t)
	w := watching(t, root)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "pkg/inner/f.go"), "1")
	before := known(t, w)
	must(t, os.Rename(filepath.Join(outside, "pkg"), filepath.Join(root, "pkg")))
	moved := known(t, w)
	if moved == before {
		t.Fatal("moving a folder in did not move the token")
	}
	write(t, filepath.Join(root, "pkg/inner/f.go"), "2")
	if after := known(t, w); after == moved {
		t.Fatal("an edit inside a folder moved in did not move the token")
	}
}

func TestANewNestedFolderIsWatchedToItsLeaves(t *testing.T) {
	root := tree(t)
	w := watching(t, root)
	write(t, filepath.Join(root, "n/m/o/p.go"), "1")
	made := known(t, w)
	write(t, filepath.Join(root, "n/m/o/p.go"), "2")
	if after := known(t, w); after == made {
		t.Fatal("an edit in a nested new folder did not move the token")
	}
}

func TestAFolderMovedOutStartsANewEpoch(t *testing.T) {
	root := tree(t)
	w := watching(t, root)
	before := known(t, w)
	must(t, os.Rename(filepath.Join(root, "src"), filepath.Join(root, "lib")))
	after := known(t, w)
	if after.Epoch == before.Epoch {
		t.Fatal("a folder rename kept the epoch")
	}
	write(t, filepath.Join(root, "lib/deep/c.go"), "2")
	if again := known(t, w); again == after {
		t.Fatal("an edit under the renamed folder did not move the token")
	}
}

func TestHolesInTheWatchAnswerUnknown(t *testing.T) {
	cases := map[string]func(t *testing.T, root string){
		"symlink out of the tree": func(t *testing.T, root string) {
			t.Helper()
			must(t, os.Symlink(t.TempDir(), filepath.Join(root, "out")))
		},
		"symlink to an absolute outside file": func(t *testing.T, root string) {
			t.Helper()
			must(t, os.Symlink("/etc/hostname", filepath.Join(root, "host")))
		},
		"symlink into the state folder": func(t *testing.T, root string) {
			t.Helper()
			must(t, os.Symlink("../.shinsoku/runs/x/report.json", filepath.Join(root, "src/report.json")))
		},
		"symlink to the vtc folder": func(t *testing.T, root string) {
			t.Helper()
			must(t, os.Symlink(filepath.Join(root, ".vtc"), filepath.Join(root, "vtc")))
		},
		"symlink into the git objects": func(t *testing.T, root string) {
			t.Helper()
			must(t, os.Symlink(".git/objects/ab", filepath.Join(root, "objects")))
		},
		"hard link inside the tree": func(t *testing.T, root string) {
			t.Helper()
			must(t, os.Link(filepath.Join(root, "a.txt"), filepath.Join(root, "src/a2.txt")))
		},
		"root removed": func(t *testing.T, root string) {
			t.Helper()
			must(t, os.RemoveAll(root))
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			root := tree(t)
			w := watching(t, root)
			known(t, w)
			mutate(t, root)
			if a := w.answer(); a.Known {
				t.Fatalf("answer is known after %s", name)
			}
		})
	}
}

func TestAHardLinkPresentAtStartAnswersUnknown(t *testing.T) {
	root := tree(t)
	must(t, os.Link(filepath.Join(root, "a.txt"), filepath.Join(root, "b.txt")))
	w := watching(t, root)
	if a := w.answer(); a.Known || !strings.Contains(a.Reason, "hard link") {
		t.Fatalf("answer %+v, want unknown for a hard link", a)
	}
}

func TestQueueOverflowStartsANewEpoch(t *testing.T) {
	data, err := os.ReadFile("/proc/sys/fs/inotify/max_queued_events")
	if err != nil {
		t.Fatal("the inotify queue limit cannot be read")
	}
	limit, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || limit > 1<<20 {
		t.Fatalf("queue limit %d too large to overflow in a test", limit)
	}
	root := tree(t)
	w := watching(t, root)
	before := known(t, w)
	f1, err := os.OpenFile(filepath.Join(root, "a.txt"), os.O_WRONLY, 0)
	must(t, err)
	f2, err := os.OpenFile(filepath.Join(root, "src/b.go"), os.O_WRONLY, 0)
	must(t, err)
	for i := 0; i <= limit; i++ {
		_, _ = f1.Write([]byte("x"))
		_, _ = f2.Write([]byte("y"))
	}
	_ = f1.Close()
	_ = f2.Close()
	after := w.answer()
	if after.Known && after.Token.Epoch == before.Epoch {
		t.Fatal("an overflowed queue kept the epoch")
	}
	if _, _, state := w.status(); !strings.Contains(state, "overflowed") {
		t.Fatalf("state %q does not name the overflow", state)
	}
}

func TestAChangeMakesTheTreeLoudForTheQuietWindow(t *testing.T) {
	root := tree(t)
	w := watching(t, root)
	w.quiet = time.Hour
	write(t, filepath.Join(root, "a.txt"), "2")
	if a := w.answer(); !a.Known || a.Quiet {
		t.Fatalf("answer %+v, want known and not quiet", a)
	}
}

func TestTheWatchCapAnswersUnknown(t *testing.T) {
	root := tree(t)
	w, err := newWatcher(root, 2, time.Now)
	if err == nil {
		defer w.close()
		t.Fatal("a tree with more folders than the cap was watched")
	}
}

func TestAFolderOnAnotherFileSystemAnswersUnknown(t *testing.T) {
	root := tree(t)
	w := watching(t, root)
	w.mu.Lock()
	w.dev++
	w.walk("src")
	w.mu.Unlock()
	if a := w.answer(); a.Known {
		t.Fatal("a folder on another device was watched")
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
