package app_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/daemon"
	"github.com/versatile-sh/shinsoku/gitrepo"
)

const gateYML = `version: 1
gates:
  check:
    cache: {agreements: 1}
    steps:
      - id: a
        run: cat in.txt
        inputs: ["in.txt"]
        outputs: []
      - id: b
        run: cat ignored.txt
        inputs: ["ignored.txt"]
        needs: [a]
`

type fixture struct {
	t       *testing.T
	root    string
	home    string
	cache   string
	flags   []string
	environ []string
	stop    context.CancelFunc
	done    chan error
}

type outcome struct {
	out      string
	code     int
	replayed bool
}

func newFixture(t *testing.T, yml string, flags ...string) *fixture {
	t.Helper()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	f := &fixture{t: t, root: filepath.Join(base, "repo"), home: filepath.Join(base, "home"), cache: filepath.Join(base, "cache"), flags: flags}
	f.environ = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + f.home, "XDG_RUNTIME_DIR=" + filepath.Join(base, "run"), "XDG_CONFIG_HOME=" + filepath.Join(base, "config"), "GIT_CONFIG_NOSYSTEM=1", "LANG=C"}
	f.write("shinsoku.yml", yml)
	f.write("in.txt", "in\n")
	f.write("other.txt", "other\n")
	f.write("ignored.txt", "ignored\n")
	f.write(".gitignore", "ignored.txt\n.shinsoku/\n")
	f.write("../home/.gitconfig", "[user]\n\tname = t\n\temail = t@example.com\n")
	f.git("init", "-q", "-b", "main")
	f.git("add", "-A")
	f.git("commit", "-qm", "one")
	f.full()
	f.write("other.txt", "other 2\n")
	f.git("commit", "-qam", "two")
	f.full()
	f.start()
	return f
}

func (f *fixture) write(rel, data string) {
	f.t.Helper()
	path := filepath.Join(f.root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) git(args ...string) {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = f.root, f.environ
	if out, err := cmd.CombinedOutput(); err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (f *fixture) start() {
	f.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	f.stop, f.done = cancel, make(chan error, 1)
	go func() {
		f.done <- daemon.Serve(ctx, daemon.Options{Root: f.root, Version: app.Version, Environ: f.environ, Quiet: 20 * time.Millisecond, Now: time.Now})
	}()
	f.t.Cleanup(f.kill)
	sock, _ := daemon.SocketPath(f.environ, f.root, app.Version)
	for range 500 {
		if a := daemon.Ask(sock, app.Version); a.Known {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatal("the daemon did not answer")
}

func (f *fixture) kill() {
	if f.stop != nil {
		f.stop()
		<-f.done
		f.stop = nil
	}
}

func (f *fixture) env(environ []string) app.Env {
	env := app.Env{Now: time.Now, Dir: f.root, Environ: environ, CPUs: 2, Cache: f.cache, Temp: f.t.TempDir(), Config: f.t.TempDir()}
	env.Registry = app.DefaultRegistry(environ)
	env.Registry.Repo = gitrepo.Repo{Now: time.Now, Environ: environ}
	return env
}

func (f *fixture) full() outcome {
	f.t.Helper()
	var out, errOut bytes.Buffer
	code := app.Run(context.Background(), f.env(f.environ), append([]string{"run", "--ui", "stream", "--concurrency", "1"}, f.flags...), &out, &errOut)
	return outcome{out: out.String() + errOut.String(), code: code}
}

func (f *fixture) runWith(environ []string) outcome {
	f.t.Helper()
	args := append([]string{"run", "--ui", "stream", "--concurrency", "1"}, f.flags...)
	var out, errOut bytes.Buffer
	s := daemon.OpenIn(f.root, args, environ, app.Version, time.Now)
	if code, ok := s.Replay(&out); ok {
		return outcome{out: out.String(), code: code, replayed: true}
	}
	env := f.env(environ)
	env.Session = s
	code := app.Run(context.Background(), env, args, &out, &errOut)
	return outcome{out: out.String() + errOut.String(), code: code}
}

func (f *fixture) run() outcome { return f.runWith(f.environ) }

func (f *fixture) records() int {
	entries, _ := os.ReadDir(filepath.Join(f.root, ".shinsoku", "cache", "replay"))
	return len(entries)
}

func (f *fixture) warm() outcome {
	f.t.Helper()
	for range 50 {
		time.Sleep(30 * time.Millisecond)
		if r := f.run(); r.replayed {
			return r
		}
	}
	f.t.Fatal("no run was ever replayed")
	return outcome{}
}

var volatile = regexp.MustCompile(`\d{8}T\d{6}Z-[0-9a-f]+-parallel(-\d+)?|\d+(\.\d+)?m?s\b`)

func norm(s string) string { return volatile.ReplaceAllString(s, "X") }

func TestAReplayPrintsWhatAServedRunPrints(t *testing.T) {
	f := newFixture(t, gateYML)
	r := f.warm()
	full := f.full()
	if r.code != 0 || norm(r.out) != norm(full.out) {
		t.Fatalf("replay (exit %d):\n%s\nfull run (exit %d):\n%s", r.code, r.out, full.code, full.out)
	}
	if !strings.Contains(full.out, "ALL CACHED") {
		t.Fatalf("the oracle did not serve:\n%s", full.out)
	}
}

func TestAReplayWritesTheRecordsOfAServedRun(t *testing.T) {
	f := newFixture(t, gateYML)
	f.warm()
	before := ledgerLines(t, f)
	runs := runFolders(t, f)
	r := f.run()
	if !r.replayed {
		t.Fatal("not replayed")
	}
	if got := ledgerLines(t, f); got != before+2 {
		t.Fatalf("ledger has %d lines, want %d", got, before+2)
	}
	if got := runFolders(t, f); got != runs+1 {
		t.Fatalf("%d run folders, want %d", got, runs+1)
	}
	var out, errOut bytes.Buffer
	if code := app.Run(context.Background(), f.env(f.environ), []string{"report"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "CACHED") {
		t.Fatalf("report of the replayed run (exit %d):\n%s%s", code, out.String(), errOut.String())
	}
}

func ledgerLines(t *testing.T, f *fixture) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.root, ".shinsoku", "cache", "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Count(data, []byte("\n"))
}

func runFolders(t *testing.T, f *fixture) int {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(f.root, ".shinsoku", "runs"))
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func TestEveryChangeAfterARecordEndsInAScan(t *testing.T) {
	cases := map[string]func(f *fixture) []string{
		"edit an input":             func(f *fixture) []string { f.write("in.txt", "changed\n"); return nil },
		"edit a file no task reads": func(f *fixture) []string { f.write("other.txt", "x\n"); return nil },
		"create an untracked file":  func(f *fixture) []string { f.write("new.txt", "x\n"); return nil },
		"edit an ignored input":     func(f *fixture) []string { f.write("ignored.txt", "changed\n"); return nil },
		"delete a file":             func(f *fixture) []string { must(f.t, os.Remove(filepath.Join(f.root, "other.txt"))); return nil },
		"rename a file": func(f *fixture) []string {
			must(f.t, os.Rename(filepath.Join(f.root, "other.txt"), filepath.Join(f.root, "o.txt")))
			return nil
		},
		"chmod an input":             func(f *fixture) []string { must(f.t, os.Chmod(filepath.Join(f.root, "in.txt"), 0o755)); return nil },
		"commit":                     func(f *fixture) []string { f.write("other.txt", "y\n"); f.git("commit", "-qam", "three"); return nil },
		"lockfile-adjacent config":   func(f *fixture) []string { f.write(".npmrc", "registry=x\n"); return nil },
		"repository autocrlf config": func(f *fixture) []string { f.git("config", "core.autocrlf", "input"); return nil },
		"symlink retarget": func(f *fixture) []string {
			must(f.t, os.Symlink("other.txt", filepath.Join(f.root, "l.tmp")))
			must(f.t, os.Rename(filepath.Join(f.root, "l.tmp"), filepath.Join(f.root, "in.txt")))
			return nil
		},
		"a folder built outside and moved in": func(f *fixture) []string {
			outside := f.t.TempDir()
			must(f.t, os.MkdirAll(filepath.Join(outside, "pkg", "inner"), 0o755))
			must(f.t, os.WriteFile(filepath.Join(outside, "pkg", "inner", "x.txt"), []byte("x"), 0o644))
			must(f.t, os.Rename(filepath.Join(outside, "pkg"), filepath.Join(f.root, "pkg")))
			return nil
		},
		"a symlink out of the tree": func(f *fixture) []string {
			must(f.t, os.Symlink(f.t.TempDir(), filepath.Join(f.root, "out")))
			return nil
		},
		"a new environment variable": func(f *fixture) []string { return append(append([]string{}, f.environ...), "FEATURE_X=1") },
		"the global git configuration": func(f *fixture) []string {
			f.write("../home/.gitconfig", "[user]\n\tname = t\n\temail = t@example.com\n[core]\n\tfilemode = true\n")
			return nil
		},
		"the global excludes file": func(f *fixture) []string {
			f.write("../config/git/ignore", "other.txt\n")
			return nil
		},
		"a foreign ledger line": func(f *fixture) []string {
			path := filepath.Join(f.root, ".shinsoku", "cache", "ledger.jsonl")
			fh, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
			must(f.t, err)
			_, _ = fh.WriteString(`{"schema":1,"gate":"check","run":"other","step":"a","verdict":"miss"}` + "\n")
			must(f.t, fh.Close())
			return nil
		},
		"a ledger replaced by another of the same size": func(f *fixture) []string {
			path := filepath.Join(f.root, ".shinsoku", "cache", "ledger.jsonl")
			data, err := os.ReadFile(path)
			must(f.t, err)
			edited := bytes.Replace(data, []byte(`"verdict":"served"`), []byte(`"verdict":"absent"`), 1)
			if bytes.Equal(edited, data) {
				f.t.Fatalf("no served line in the ledger:\n%s", data)
			}
			must(f.t, os.WriteFile(path+".new", edited, 0o644))
			must(f.t, os.Rename(path+".new", path))
			return nil
		},
		"cache clear":                                  clearCache,
		"cache clear of an absolute --cache-dir":       clearCache,
		"cache clear of a --cache-dir under .shinsoku": clearCache,
	}
	flags := map[string]func(tmp string) []string{
		"cache clear of an absolute --cache-dir":       func(tmp string) []string { return []string{"--cache-dir", tmp} },
		"cache clear of a --cache-dir under .shinsoku": func(string) []string { return []string{"--cache-dir", ".shinsoku/results"} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			var extra []string
			if flagsOf, ok := flags[name]; ok {
				extra = flagsOf(t.TempDir())
			}
			f := newFixture(t, gateYML, extra...)
			f.warm()
			environ := mutate(f)
			if environ == nil {
				environ = f.environ
			}
			if r := f.runWith(environ); r.replayed {
				t.Fatalf("replayed after %s:\n%s", name, r.out)
			}
		})
	}
}

func clearCache(f *fixture) []string {
	var out bytes.Buffer
	if code := app.Run(context.Background(), f.env(f.environ), append([]string{"cache", "clear"}, f.flags...), &out, &out); code != 0 || !strings.Contains(out.String(), "deleted 2 entries") {
		f.t.Fatalf("cache clear (exit %d): %s", code, out.String())
	}
	return nil
}

func TestCacheClearWithCacheDirEndsTheReplay(t *testing.T) {
	f := newFixture(t, gateYML, "--cache-dir", t.TempDir())
	if r := f.warm(); !strings.Contains(r.out, "ALL CACHED") {
		t.Fatalf("the warm replay did not serve:\n%s", r.out)
	}
	clearCache(f)
	if r := f.run(); r.replayed || strings.Contains(r.out, "ALL CACHED") {
		t.Fatalf("replayed %v after cache clear --cache-dir:\n%s", r.replayed, r.out)
	}
}

func TestAChangeOutsideEveryKeyStillReplaysWhatAScanServes(t *testing.T) {
	f := newFixture(t, gateYML)
	f.warm()
	tool := filepath.Join(f.t.TempDir(), "tool")
	must(t, os.WriteFile(tool, []byte("v2"), 0o644))
	r := f.run()
	full := f.full()
	if !r.replayed || norm(r.out) != norm(full.out) || full.code != 0 {
		t.Fatalf("replayed %v:\n%s\nscan:\n%s", r.replayed, r.out, full.out)
	}
}

func TestAnEditAfterTheAnswerIsSeenByTheNextRun(t *testing.T) {
	f := newFixture(t, gateYML)
	f.warm()
	args := []string{"run", "--ui", "stream", "--concurrency", "1"}
	s := daemon.OpenIn(f.root, args, f.environ, app.Version, time.Now)
	f.write("in.txt", "late\n")
	var out bytes.Buffer
	if _, ok := s.Replay(&out); !ok {
		t.Fatal("a run answered before the edit was not replayed")
	}
	r := f.run()
	if r.replayed || !strings.Contains(r.out, "start    a") {
		t.Fatalf("the run after the edit (replayed %v):\n%s", r.replayed, r.out)
	}
}

func TestADaemonKilledMidRunLeavesTheScan(t *testing.T) {
	f := newFixture(t, gateYML)
	f.warm()
	args := []string{"run", "--ui", "stream", "--concurrency", "1"}
	s := daemon.OpenIn(f.root, args, f.environ, app.Version, time.Now)
	f.kill()
	_ = os.RemoveAll(filepath.Join(f.root, ".shinsoku", "cache", "replay"))
	env := f.env(f.environ)
	env.Session = s
	var out bytes.Buffer
	if code := app.Run(context.Background(), env, args, &out, &out); code != 0 || !strings.Contains(out.String(), "ALL CACHED") {
		t.Fatalf("exit %d:\n%s", code, out.String())
	}
	if f.records() != 0 {
		t.Fatal("a record was kept without a daemon to confirm the token")
	}
	if r := f.run(); r.replayed || r.code != 0 {
		t.Fatalf("with no daemon: replayed %v, exit %d", r.replayed, r.code)
	}
}

func TestTwoClientsAtOnce(t *testing.T) {
	f := newFixture(t, gateYML)
	want := norm(f.warm().out)
	runs := runFolders(t, f)
	var wg sync.WaitGroup
	results := make([]outcome, 4)
	for i := range results {
		wg.Go(func() { results[i] = f.run() })
	}
	wg.Wait()
	for i, r := range results {
		if r.code != 0 || norm(r.out) != want {
			t.Fatalf("client %d (replayed %v, exit %d):\n%s", i, r.replayed, r.code, r.out)
		}
	}
	if got := runFolders(t, f); got != runs+len(results) {
		t.Fatalf("%d run folders, want %d", got, runs+len(results))
	}
	if r := f.full(); r.code != 0 || !strings.Contains(r.out, "ALL CACHED") {
		t.Fatalf("after two clients the scan says:\n%s", r.out)
	}
}

func TestARunThatRanATaskKeepsNoRecord(t *testing.T) {
	f := newFixture(t, strings.Replace(gateYML, "        needs: [a]\n", "        needs: [a]\n      - id: c\n        run: \"true\"\n        cache: false\n", 1))
	for range 5 {
		time.Sleep(30 * time.Millisecond)
		if r := f.run(); r.replayed {
			t.Fatal("a run with an uncached task was replayed")
		}
	}
	if f.records() != 0 {
		t.Fatal("a run with an uncached task kept a record")
	}
}

func TestARunBeforeTheCacheIsTrustedKeepsNoRecord(t *testing.T) {
	f := newFixture(t, strings.Replace(gateYML, "agreements: 1", "agreements: 3", 1))
	for i := range 6 {
		time.Sleep(30 * time.Millisecond)
		if r := f.run(); r.replayed || f.records() != 0 {
			t.Fatalf("run %d before trust: replayed %v, %d records", i+1, r.replayed, f.records())
		}
	}
}

func TestAGateWithToolsKeepsNoRecord(t *testing.T) {
	f := newFixture(t, strings.Replace(gateYML, "    cache: {agreements: 1}\n", "    cache: {agreements: 1}\n    tools: [\"echo tool\"]\n", 1))
	for range 5 {
		time.Sleep(30 * time.Millisecond)
		if r := f.run(); r.replayed {
			t.Fatal("a run of a gate with tools was replayed")
		}
	}
	if f.records() != 0 {
		t.Fatal("a run of a gate with tools kept a record")
	}
}

func TestADeletedOutputEndsInAScan(t *testing.T) {
	yml := strings.Replace(gateYML, "run: cat in.txt\n        inputs: [\"in.txt\"]\n        outputs: []\n", "run: mkdir -p dist && cp in.txt dist/a.js\n        inputs: [\"in.txt\"]\n        outputs: [\"dist/a.js\"]\n", 1)
	f := newFixture(t, yml)
	for range 6 {
		time.Sleep(30 * time.Millisecond)
		f.run()
	}
	out := filepath.Join(f.root, "dist", "a.js")
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("the task never produced its output: %v", err)
	}
	must(t, os.Remove(out))
	if r := f.run(); r.replayed {
		t.Fatalf("replayed after an output was deleted:\n%s", r.out)
	}
}

func TestARestartedDaemonSendsTheNextRunToTheScan(t *testing.T) {
	f := newFixture(t, gateYML)
	f.warm()
	f.kill()
	f.start()
	if r := f.run(); r.replayed {
		t.Fatalf("a record of the old daemon was replayed:\n%s", r.out)
	}
	if r := f.warm(); !r.replayed || r.code != 0 {
		t.Fatalf("after the restart the next run did not warm up: %+v", r)
	}
}

func TestAnotherVersionOfTheBinaryFindsNoDaemon(t *testing.T) {
	f := newFixture(t, gateYML)
	f.warm()
	if s := daemon.OpenIn(f.root, []string{"run"}, f.environ, app.Version+"-next", time.Now); s != nil {
		t.Fatal("a session opened against the daemon of another version")
	}
}

func TestTheDaemonOffSwitch(t *testing.T) {
	f := newFixture(t, gateYML)
	f.warm()
	for _, extra := range []string{"SHINSOKU_DAEMON=off", "CI=true"} {
		environ := append(append([]string{}, f.environ...), extra)
		if s := daemon.OpenIn(f.root, []string{"run"}, environ, app.Version, time.Now); s != nil {
			t.Fatalf("%s opened a session", extra)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestAServedRunOfAnotherProcessDoesNotEndTheReplay(t *testing.T) {
	f := newFixture(t, gateYML)
	f.warm()
	f.full()
	if r := f.run(); !r.replayed {
		t.Fatalf("a full run that only served ended the replay:\n%s", r.out)
	}
	f.full()
	f.full()
	r := f.run()
	if !r.replayed {
		t.Fatalf("not replayed after more full runs:\n%s", r.out)
	}
	if got, want := ledgerLines(t, f)%2, 0; got != want {
		t.Fatalf("the ledger holds a torn line count")
	}
}

func TestAReplayDoesNotRewriteItsRecord(t *testing.T) {
	f := newFixture(t, gateYML)
	f.warm()
	dir := filepath.Join(f.root, ".shinsoku", "cache", "replay")
	entries, err := os.ReadDir(dir)
	must(t, err)
	var path string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			path = filepath.Join(dir, e.Name())
		}
	}
	before, err := os.Stat(path)
	must(t, err)
	for range 3 {
		if r := f.run(); !r.replayed {
			t.Fatalf("not replayed:\n%s", r.out)
		}
	}
	after, err := os.Stat(path)
	must(t, err)
	if !os.SameFile(before, after) || !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("the record was rewritten by a replay")
	}
}
