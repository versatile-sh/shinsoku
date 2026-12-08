package sched_test

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/versatile-sh/shinsoku/core/sched"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

func persistent(id string, with ...string) port.Step {
	return port.Step{ID: id, Run: []string{"cmd " + id}, Persistent: true, With: with}
}

func TestWithStartsCompanionsInOnePassBeforeAnyEnds(t *testing.T) {
	g := port.Gate{Name: "dev", Steps: []port.Step{persistent("web", "api", "db"), persistent("api"), persistent("db")}}
	started := make(chan string, 3)
	run := func(ctx context.Context, s port.Step) port.Outcome {
		started <- s.ID
		<-ctx.Done()
		return port.Outcome{Status: schema.StatusCancelled, ExitCode: schema.NoExit}
	}
	ctx, cancel := context.WithCancel(t.Context())
	var res sched.Result
	var wg sync.WaitGroup
	wg.Go(func() { res = sched.Scheduler{Now: clock(), Run: run}.Execute(ctx, g, sched.Options{Jobs: 3}) })
	var got []string
	for range 3 {
		got = append(got, <-started)
	}
	cancel()
	wg.Wait()
	slices.Sort(got)
	if !slices.Equal(got, []string{"api", "db", "web"}) {
		t.Fatalf("started %v", got)
	}
	if res.Status != schema.StatusCancelled {
		t.Fatalf("status %s", res.Status)
	}
	for _, r := range res.Steps {
		if r.Status != schema.StatusCancelled {
			t.Errorf("%s ended %s", r.ID, r.Status)
		}
	}
}

func TestWithGroupWaitsForRoomAndStartsTogether(t *testing.T) {
	g := port.Gate{Name: "dev", Steps: []port.Step{step("prep"), persistent("web", "api"), persistent("api")}}
	g.Steps[1].Needs = []string{"prep"}
	rec := &recorder{feed: make(chan event, 16)}
	release := make(chan struct{})
	run := func(ctx context.Context, s port.Step) port.Outcome {
		if s.Persistent {
			<-ctx.Done()
			return port.Outcome{Status: schema.StatusCancelled, ExitCode: schema.NoExit}
		}
		<-release
		return port.Outcome{Status: schema.StatusPassed}
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan sched.Result)
	go func() {
		done <- sched.Scheduler{Now: clock(), Run: run, Observer: rec}.Execute(ctx, g, sched.Options{Jobs: 2})
	}()
	close(release)
	var order []string
	for len(order) < 3 {
		if e := <-rec.feed; e.kind == "start" {
			order = append(order, e.id)
		}
	}
	cancel()
	<-done
	if order[0] != "prep" || !slices.Contains(order[1:], "web") || !slices.Contains(order[1:], "api") {
		t.Fatalf("start order %v", order)
	}
}

func TestPersistentCrashDoesNotSkipUnrelatedWork(t *testing.T) {
	g := port.Gate{Name: "dev", Steps: []port.Step{persistent("dev"), step("lint")}}
	s := sched.Scheduler{Now: clock(), Run: outcomes(map[string]port.Outcome{"dev": failed(1)})}
	got := statuses(s.Execute(t.Context(), g, sched.Options{Jobs: 2}))
	if got["dev"] != schema.StatusFailed || got["lint"] != schema.StatusPassed {
		t.Fatalf("statuses %v", got)
	}
}
