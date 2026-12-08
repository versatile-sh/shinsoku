package watchloop_test

import (
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/core/watchloop"
)

func TestARunningTaskThatIsNotRestartableKeepsRunning(t *testing.T) {
	cfg := config()
	cfg.Restartable = func(task string) bool { return task != "api" }
	l, err := watchloop.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	l.Begin()
	l.Handle(watchloop.Changed{Paths: []string{"api/a.go", "web/x.ts"}, At: at(0)})
	got := l.Handle(watchloop.Tick{At: at(200)})
	if len(got) != 2 {
		t.Fatalf("actions %#v", got)
	}
	var cancelled, noted []string
	for _, a := range got {
		switch a := a.(type) {
		case watchloop.Cancel:
			cancelled = append(cancelled, a.Task)
		case watchloop.Note:
			noted = append(noted, a.Text)
		}
	}
	if len(cancelled) != 1 || cancelled[0] != "web" {
		t.Fatalf("cancelled %v", cancelled)
	}
	if len(noted) != 1 || !strings.Contains(noted[0], "api keeps running") {
		t.Fatalf("notes %v", noted)
	}
}
