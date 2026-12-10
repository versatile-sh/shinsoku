package sched_test

import (
	"slices"
	"testing"

	"github.com/versatile-sh/shinsoku/core/sched"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

func goStep(id, cmd string, needs ...string) port.Step {
	return port.Step{ID: id, Run: []string{cmd}, Needs: needs}
}

func position(rec *recorder, kind, id string) int {
	return slices.IndexFunc(rec.events, func(e event) bool { return e.kind == kind && e.id == id })
}

func executeWarm(t *testing.T, steps []port.Step, results map[string]port.Outcome, opt sched.Options) (sched.Result, *recorder) {
	t.Helper()
	rec := &recorder{}
	s := sched.Scheduler{Now: clock(), Run: outcomes(results), Observer: rec}
	return s.Execute(t.Context(), port.Gate{Name: "check", Steps: steps}, opt), rec
}

func requirePassed(t *testing.T, res sched.Result) {
	t.Helper()
	for _, r := range res.Steps {
		if r.Status != schema.StatusPassed {
			t.Errorf("%s: %s (%s)", r.ID, r.Status, r.Reason)
		}
	}
}

func TestGoVetAndTestStartAfterGoBuildEnds(t *testing.T) {
	steps := []port.Step{goStep("vet", "go vet ./..."), goStep("test", "go test -count=1 ./..."), goStep("build", "go build ./...")}
	res, rec := executeWarm(t, steps, nil, sched.Options{Jobs: 4})
	requirePassed(t, res)
	end := position(rec, "end", "build")
	for _, id := range []string{"vet", "test"} {
		if at := position(rec, "start", id); at < end {
			t.Errorf("%s started at event %d, before build ended at %d", id, at, end)
		}
	}
	if position(rec, "start", "build") != 0 {
		t.Errorf("build did not start first: %v", rec.events)
	}
}

func TestGoVetAndTestStartTogetherAfterTheBuild(t *testing.T) {
	steps := []port.Step{goStep("build", "go build ./..."), goStep("vet", "go vet ./..."), goStep("test", "go test ./...")}
	_, rec := executeWarm(t, steps, nil, sched.Options{Jobs: 4})
	end := position(rec, "end", "build")
	if position(rec, "start", "vet") != end+1 || position(rec, "start", "test") != end+2 {
		t.Fatalf("vet and test did not start together right after build: %v", rec.events)
	}
}

func TestGoInstallAndAnEnvPrefixCount(t *testing.T) {
	steps := []port.Step{goStep("test", "CGO_ENABLED=0 go test ./..."), goStep("install", "go install ./cmd/...")}
	res, rec := executeWarm(t, steps, nil, sched.Options{Jobs: 4})
	requirePassed(t, res)
	if position(rec, "start", "test") < position(rec, "end", "install") {
		t.Fatalf("test started before install ended: %v", rec.events)
	}
}

func TestOnlyGoVetAndTestWait(t *testing.T) {
	steps := []port.Step{goStep("lint", "golangci-lint run"), goStep("list", "go list ./..."), goStep("build", "go build ./...")}
	_, rec := executeWarm(t, steps, nil, sched.Options{Jobs: 4})
	if position(rec, "end", "build") < 3 {
		t.Fatalf("a step that is not go vet or go test waited for the build: %v", rec.events)
	}
}

func TestAStepInAnotherDirectoryDoesNotWait(t *testing.T) {
	build := goStep("build", "go build ./...")
	vet := goStep("vet", "go vet ./...")
	vet.Dir = "tools"
	_, rec := executeWarm(t, []port.Step{build, vet}, nil, sched.Options{Jobs: 4})
	if position(rec, "end", "build") < 2 {
		t.Fatalf("vet in another directory waited for the build: %v", rec.events)
	}
}

func TestSameDirectoryIsComparedClean(t *testing.T) {
	build := goStep("build", "go build ./...")
	build.Dir = "."
	vet := goStep("vet", "go vet ./...")
	_, rec := executeWarm(t, []port.Step{vet, build}, nil, sched.Options{Jobs: 4})
	if position(rec, "start", "vet") < position(rec, "end", "build") {
		t.Fatalf("vet started before build ended: %v", rec.events)
	}
}

func TestVetRunsWhileTheBuildWaitsForItsNeeds(t *testing.T) {
	steps := []port.Step{goStep("gen", "make gen"), goStep("build", "go build ./...", "gen"), goStep("vet", "go vet ./...")}
	res, rec := executeWarm(t, steps, nil, sched.Options{Jobs: 4})
	requirePassed(t, res)
	if position(rec, "start", "vet") > position(rec, "end", "gen") {
		t.Fatalf("vet waited for a build that was not ready: %v", rec.events)
	}
}

func TestABuildThatNeedsTheVetThroughAnotherStepDoesNotDeadlock(t *testing.T) {
	steps := []port.Step{goStep("vet", "go vet ./..."), goStep("pack", "make pack", "vet"), goStep("build", "go build ./...", "pack")}
	res, _ := executeWarm(t, steps, nil, sched.Options{Jobs: 4})
	requirePassed(t, res)
}

func TestVetWaitsForABuildBehindALockAndNothingIsSkipped(t *testing.T) {
	hold := goStep("hold", "make hold")
	hold.Locks = []string{"cache"}
	build := goStep("build", "go build ./...")
	build.Locks = []string{"cache"}
	res, rec := executeWarm(t, []port.Step{hold, build, goStep("vet", "go vet ./...")}, nil, sched.Options{Jobs: 4})
	requirePassed(t, res)
	if position(rec, "start", "vet") < position(rec, "end", "build") {
		t.Fatalf("vet started before build ended: %v", rec.events)
	}
}

func TestOneJobStartsTheBuildFirstWhateverTheOrder(t *testing.T) {
	steps := []port.Step{goStep("test", "go test ./..."), goStep("vet", "go vet ./..."), goStep("build", "go build ./...")}
	res, rec := executeWarm(t, steps, nil, sched.Options{Jobs: 1})
	requirePassed(t, res)
	if position(rec, "start", "build") != 0 {
		t.Fatalf("build did not start first: %v", rec.events)
	}
}

func TestAFailedBuildStillLetsVetAndTestRun(t *testing.T) {
	steps := []port.Step{goStep("vet", "go vet ./..."), goStep("test", "go test ./..."), goStep("build", "go build ./...")}
	res, _ := executeWarm(t, steps, map[string]port.Outcome{"build": failed(1)}, sched.Options{Jobs: 4})
	got := statuses(res)
	if got["build"] != schema.StatusFailed || got["vet"] != schema.StatusPassed || got["test"] != schema.StatusPassed {
		t.Fatalf("statuses %v", got)
	}
}

func TestAFailedBuildUnderFailFastSkipsVetAndTestWithoutHanging(t *testing.T) {
	steps := []port.Step{goStep("vet", "go vet ./..."), goStep("test", "go test ./..."), goStep("build", "go build ./...")}
	res, _ := executeWarm(t, steps, map[string]port.Outcome{"build": failed(1)}, sched.Options{Jobs: 4, FailFast: true})
	got := statuses(res)
	if got["build"] != schema.StatusFailed || got["vet"] != schema.StatusSkipped || got["test"] != schema.StatusSkipped {
		t.Fatalf("statuses %v", got)
	}
}
