package watchloop_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/core/watchloop"
	"github.com/versatile-sh/shinsoku/port"
)

var t0 = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

func at(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }

func selectByDir(paths []string) map[string][]string {
	out := map[string][]string{}
	for _, p := range paths {
		switch {
		case strings.HasPrefix(p, "api/"):
			out["api"] = nil
		case strings.HasPrefix(p, "web/"):
			out["web"] = nil
		case strings.HasPrefix(p, "lib/"):
			out["api"], out["web"] = nil, nil
		}
	}
	return out
}

func selectSteps(paths []string) map[string][]string {
	out := map[string][]string{}
	for _, p := range paths {
		pkg, _, _ := strings.Cut(p, "/")
		out["api"] = append(out["api"], pkg+"#build")
	}
	return out
}

func config() watchloop.Config {
	return watchloop.Config{
		Tasks:       []string{"web", "api"},
		StateDir:    ".shinsoku",
		ConfigFiles: []string{"shinsoku.yml"},
		Select:      selectByDir,
		Ignored: func(paths []string) []string {
			var out []string
			for _, p := range paths {
				if strings.HasSuffix(p, ".swp") {
					out = append(out, p)
				}
			}
			return out
		},
		Output: func(p string) bool { return strings.HasPrefix(p, "api/bin/") },
	}
}

type session struct {
	t    *testing.T
	loop *watchloop.Loop
}

func begin(t *testing.T, cfg watchloop.Config) *session {
	t.Helper()
	l, err := watchloop.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := &session{t: t, loop: l}
	s.expect(l.Begin(), watchloop.Start{Task: "api", Run: 1, Reason: "first run"}, watchloop.Start{Task: "web", Run: 2, Reason: "first run"})
	s.expect(l.Handle(watchloop.Finished{Task: "api", Run: 1}))
	s.expect(l.Handle(watchloop.Finished{Task: "web", Run: 2}))
	return s
}

func (s *session) expect(got []watchloop.Action, want ...watchloop.Action) {
	s.t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		s.t.Fatalf("actions\n got %#v\nwant %#v", got, want)
	}
}

func starts(actions []watchloop.Action) []string {
	var out []string
	for _, a := range actions {
		if st, ok := a.(watchloop.Start); ok {
			out = append(out, st.Task)
		}
	}
	return out
}

func TestDebounceWaitsForQuiet(t *testing.T) {
	s := begin(t, config())
	s.expect(s.loop.Handle(watchloop.Changed{Paths: []string{"api/a.go"}, At: at(0)}), watchloop.Wake{At: at(200)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(199)}), watchloop.Wake{At: at(200)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(200)}), watchloop.Start{Task: "api", Run: 3, Reason: "api/a.go changed"})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(400)}))
}

func TestBurstCoalescesIntoOneRun(t *testing.T) {
	s := begin(t, config())
	s.expect(s.loop.Handle(watchloop.Changed{Paths: []string{"api/a.go.tmp"}, At: at(0)}), watchloop.Wake{At: at(200)})
	s.expect(s.loop.Handle(watchloop.Changed{Paths: []string{"api/a.go.tmp", "api/a.go"}, At: at(50)}), watchloop.Wake{At: at(250)})
	s.expect(s.loop.Handle(watchloop.Changed{Paths: []string{"web/x.ts"}, At: at(120)}), watchloop.Wake{At: at(320)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(200)}), watchloop.Wake{At: at(320)})
	got := s.loop.Handle(watchloop.Tick{At: at(320)})
	if want := []string{"api", "web"}; !slices.Equal(starts(got), want) {
		t.Fatalf("started %v, want one run each of %v: %#v", starts(got), want, got)
	}
}

func TestMaxWaitBoundsAConstantStream(t *testing.T) {
	s := begin(t, config())
	for ms := 0; ms < 3000; ms += 100 {
		got := s.loop.Handle(watchloop.Changed{Paths: []string{"api/log.go"}, At: at(ms)})
		if w := got[0].(watchloop.Wake); w.At.After(at(2000)) {
			t.Fatalf("at %dms the wake is %v, past the 2s max wait", ms, w.At.Sub(t0))
		}
		if ms == 2000 {
			s.expect(s.loop.Handle(watchloop.Tick{At: at(2000)}), watchloop.Start{Task: "api", Run: 3, Reason: "api/log.go changed"})
			return
		}
	}
}

func TestOwnOutputsStateAndGitNeverTrigger(t *testing.T) {
	s := begin(t, config())
	s.expect(s.loop.Handle(watchloop.Changed{Paths: []string{"api/bin/server", ".shinsoku/runs/x/report.json", ".git/index", "sub/.git/HEAD"}, At: at(0)}))
	s.expect(s.loop.Handle(watchloop.Tick{At: at(1000)}))
	s.expect(s.loop.Handle(watchloop.Changed{Paths: []string{"api/.a.go.swp"}, At: at(1000)}), watchloop.Wake{At: at(1200)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(1200)}))
}

func TestARunWritingItsOutputsDoesNotRestartItself(t *testing.T) {
	s := begin(t, config())
	s.loop.Handle(watchloop.Changed{Paths: []string{"api/a.go"}, At: at(0)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(200)}), watchloop.Start{Task: "api", Run: 3, Reason: "api/a.go changed"})
	s.expect(s.loop.Handle(watchloop.Changed{Paths: []string{"api/bin/server"}, At: at(300)}))
	s.expect(s.loop.Handle(watchloop.Finished{Task: "api", Run: 3}))
	s.expect(s.loop.Handle(watchloop.Tick{At: at(600)}))
	if len(s.loop.Running()) != 0 {
		t.Fatalf("still running %v after its own output changed", s.loop.Running())
	}
}

func TestChangeDuringARunCancelsAndRestartsOnlyAffectedTasks(t *testing.T) {
	s := begin(t, config())
	s.loop.Handle(watchloop.Changed{Paths: []string{"lib/x.go"}, At: at(0)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(200)}),
		watchloop.Start{Task: "api", Run: 3, Reason: "lib/x.go changed"}, watchloop.Start{Task: "web", Run: 4, Reason: "lib/x.go changed"})
	s.loop.Handle(watchloop.Changed{Paths: []string{"api/a.go"}, At: at(300)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(500)}), watchloop.Cancel{Task: "api", Run: 3})
	s.loop.Handle(watchloop.Changed{Paths: []string{"api/b.go"}, At: at(550)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(750)}))
	if want := map[string]int{"api": 3, "web": 4}; !reflect.DeepEqual(s.loop.Running(), want) {
		t.Fatalf("running %v, want %v: one run per task until the cancelled one ends", s.loop.Running(), want)
	}
	s.expect(s.loop.Handle(watchloop.Finished{Task: "api", Run: 3}), watchloop.Start{Task: "api", Run: 5, Reason: "api/b.go changed"})
	s.expect(s.loop.Handle(watchloop.Finished{Task: "api", Run: 3}))
	s.expect(s.loop.Handle(watchloop.Finished{Task: "web", Run: 4}))
	if want := map[string]int{"api": 5}; !reflect.DeepEqual(s.loop.Running(), want) {
		t.Fatalf("running %v, want %v", s.loop.Running(), want)
	}
}

func TestModuleFilesSelectEverything(t *testing.T) {
	for _, f := range []string{"go.mod", "go.sum", "svc/go.work", "go.work.sum"} {
		s := begin(t, config())
		s.loop.Handle(watchloop.Changed{Paths: []string{f}, At: at(0)})
		got := s.loop.Handle(watchloop.Tick{At: at(200)})
		if want := []string{"api", "web"}; !slices.Equal(starts(got), want) {
			t.Fatalf("%s started %v, want %v", f, starts(got), want)
		}
	}
}

func TestConfigFileChangeReloadsTheConfig(t *testing.T) {
	s := begin(t, config())
	s.loop.Handle(watchloop.Changed{Paths: []string{"api/a.go"}, At: at(0)})
	s.loop.Handle(watchloop.Tick{At: at(200)})
	s.loop.Handle(watchloop.Changed{Paths: []string{"shinsoku.yml", "web/x.ts"}, At: at(300)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(500)}),
		watchloop.Note{Text: "shinsoku.yml changed: reloading the config"}, watchloop.Cancel{Task: "api", Run: 3}, watchloop.Reload{Reason: "shinsoku.yml changed"})
	s.expect(s.loop.Handle(watchloop.Finished{Task: "api", Run: 3}))
	next := config()
	next.Tasks = []string{"api", "docs"}
	s.expect(s.loop.Handle(watchloop.Reloaded{Config: next}),
		watchloop.Start{Task: "api", Run: 4, Reason: "config reloaded"}, watchloop.Start{Task: "docs", Run: 5, Reason: "config reloaded"})
}

func TestABrokenConfigFileKeepsThePreviousConfig(t *testing.T) {
	s := begin(t, config())
	s.loop.Handle(watchloop.Changed{Paths: []string{"shinsoku.yml"}, At: at(0)})
	s.loop.Handle(watchloop.Tick{At: at(200)})
	got := s.loop.Handle(watchloop.Reloaded{Err: errors.New("shinsoku.yml: line 3: bad indent")})
	if note, ok := got[0].(watchloop.Note); !ok || !strings.Contains(note.Text, "previous one stays") {
		t.Fatalf("first action %#v, want a note that the previous config stays", got[0])
	}
	if want := []string{"api", "web"}; !slices.Equal(starts(got), want) {
		t.Fatalf("started %v, want the previous tasks %v", starts(got), want)
	}
}

func TestInterruptCancelsEverythingAndStopsAfterTheLastRun(t *testing.T) {
	s := begin(t, config())
	s.loop.Handle(watchloop.Changed{Paths: []string{"lib/x.go"}, At: at(0)})
	s.loop.Handle(watchloop.Tick{At: at(200)})
	s.loop.Handle(watchloop.Changed{Paths: []string{"api/a.go"}, At: at(250)})
	s.expect(s.loop.Handle(watchloop.Interrupt{}), watchloop.Cancel{Task: "api", Run: 3}, watchloop.Cancel{Task: "web", Run: 4})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(450)}))
	s.expect(s.loop.Handle(watchloop.Finished{Task: "api", Run: 3}))
	s.expect(s.loop.Handle(watchloop.Finished{Task: "web", Run: 4}), watchloop.Stop{})
}

func TestNewRefusesNoTasks(t *testing.T) {
	cfg := config()
	cfg.Tasks = nil
	if _, err := watchloop.New(cfg); err == nil {
		t.Fatal("New accepted a session with no task")
	}
}

func TestARerunCarriesOnlyTheStepsTheChangeReaches(t *testing.T) {
	cfg := config()
	cfg.Select = selectSteps
	s := begin(t, cfg)
	s.loop.Handle(watchloop.Changed{Paths: []string{"ui/a.ts"}, At: at(0)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(200)}), watchloop.Start{Task: "api", Run: 3, Reason: "ui/a.ts changed", Steps: []string{"ui#build"}})
}

func TestARestartAfterACancelKeepsTheStepsOfTheCancelledRun(t *testing.T) {
	cfg := config()
	cfg.Select = selectSteps
	s := begin(t, cfg)
	s.loop.Handle(watchloop.Changed{Paths: []string{"ui/a.ts"}, At: at(0)})
	s.loop.Handle(watchloop.Tick{At: at(200)})
	s.loop.Handle(watchloop.Changed{Paths: []string{"web/b.ts"}, At: at(300)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(500)}), watchloop.Cancel{Task: "api", Run: 3})
	s.loop.Handle(watchloop.Changed{Paths: []string{"db/c.ts"}, At: at(550)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(750)}))
	s.expect(s.loop.Handle(watchloop.Finished{Task: "api", Run: 3}),
		watchloop.Start{Task: "api", Run: 4, Reason: "db/c.ts changed", Steps: []string{"db#build", "ui#build", "web#build"}})
}

func TestARestartOfAWholeRunStaysWhole(t *testing.T) {
	cfg := config()
	cfg.Select = selectSteps
	l, err := watchloop.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := &session{t: t, loop: l}
	l.Begin()
	l.Handle(watchloop.Changed{Paths: []string{"ui/a.ts"}, At: at(0)})
	s.expect(l.Handle(watchloop.Tick{At: at(200)}), watchloop.Cancel{Task: "api", Run: 1})
	got := l.Handle(watchloop.Finished{Task: "api", Run: 1})
	if st, ok := got[0].(watchloop.Start); !ok || st.Steps != nil {
		t.Fatalf("%#v, want a whole restart: the cancelled first run had not finished every step", got)
	}
}

func TestUnchangedContentDoesNotRerun(t *testing.T) {
	cfg := config()
	cfg.Unchanged = func(paths []string) []string {
		return slices.DeleteFunc(slices.Clone(paths), func(p string) bool { return p != "api/same.go" })
	}
	s := begin(t, cfg)
	s.loop.Handle(watchloop.Changed{Paths: []string{"api/same.go"}, At: at(0)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(200)}))
	s.loop.Handle(watchloop.Changed{Paths: []string{"api/same.go", "web/x.ts"}, At: at(300)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(500)}), watchloop.Start{Task: "web", Run: 3, Reason: "web/x.ts changed"})
}

func TestASameContentRevertWhileARunReadsThePathRestartsIt(t *testing.T) {
	cfg := config()
	cfg.Unchanged = func(paths []string) []string { return slices.Clone(paths) }
	cfg.Reads = func(task, p string) bool { return task == "api" && strings.HasPrefix(p, "api/") }
	idle := begin(t, cfg)
	idle.loop.Handle(watchloop.Changed{Paths: []string{"api/a.go"}, At: at(0)})
	idle.expect(idle.loop.Handle(watchloop.Tick{At: at(200)}))
	l, err := watchloop.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	l.Begin()
	l.Handle(watchloop.Changed{Paths: []string{"api/a.go", "web/x.ts"}, At: at(0)})
	got := l.Handle(watchloop.Tick{At: at(200)})
	if want := []watchloop.Action{watchloop.Cancel{Task: "api", Run: 1}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("%#v, want only api restarted: it runs and may have read api/a.go between the edit and the revert", got)
	}
}

func TestAFailedTaskRerunsWholeUntilItPasses(t *testing.T) {
	cfg := config()
	cfg.Select = selectSteps
	s := begin(t, cfg)
	s.loop.Handle(watchloop.Changed{Paths: []string{"ui/a.ts"}, At: at(0)})
	s.loop.Handle(watchloop.Tick{At: at(200)})
	s.expect(s.loop.Handle(watchloop.Finished{Task: "api", Run: 3, Failed: true}))
	s.loop.Handle(watchloop.Changed{Paths: []string{"web/b.ts"}, At: at(300)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(500)}), watchloop.Start{Task: "api", Run: 4, Reason: "web/b.ts changed"})
	s.expect(s.loop.Handle(watchloop.Finished{Task: "api", Run: 4}))
	s.loop.Handle(watchloop.Changed{Paths: []string{"web/c.ts"}, At: at(600)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(800)}), watchloop.Start{Task: "api", Run: 5, Reason: "web/c.ts changed", Steps: []string{"web#build"}})
}

func TestAChangeDuringAReloadWaitsForTheReloadedConfig(t *testing.T) {
	s := begin(t, config())
	s.loop.Handle(watchloop.Changed{Paths: []string{"shinsoku.yml"}, At: at(0)})
	s.loop.Handle(watchloop.Tick{At: at(200)})
	s.loop.Handle(watchloop.Changed{Paths: []string{"api/a.go"}, At: at(250)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(450)}), watchloop.Wake{At: at(650)})
	got := s.loop.Handle(watchloop.Reloaded{Config: config()})
	if want := []string{"api", "web"}; !slices.Equal(starts(got), want) {
		t.Fatalf("started %v, want %v", starts(got), want)
	}
}

func TestALostChangeReloadsAndRerunsEverything(t *testing.T) {
	s := begin(t, config())
	s.loop.Handle(watchloop.Changed{Paths: []string{port.Lost}, At: at(0)})
	s.expect(s.loop.Handle(watchloop.Tick{At: at(200)}),
		watchloop.Note{Text: "the watcher may have missed a change: reloading the config"}, watchloop.Reload{Reason: "the watcher may have missed a change"})
	got := s.loop.Handle(watchloop.Reloaded{Config: config()})
	if want := []string{"api", "web"}; !slices.Equal(starts(got), want) {
		t.Fatalf("started %v, want %v", starts(got), want)
	}
}
