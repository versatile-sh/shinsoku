package plan_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/core/plan"
	"github.com/versatile-sh/shinsoku/port"
)

func ws() port.Workspace {
	return port.Workspace{Manager: "pnpm", Packages: []port.Package{
		{Name: "@acme/ui", Dir: "packages/ui", Scripts: map[string]string{"build": "tsc", "lint": "eslint ."}},
		{Name: "docs", Dir: "apps/docs", Scripts: map[string]string{"lint": "eslint ."}},
		{Name: "web", Dir: "apps/web", Scripts: map[string]string{"build": "next build", "test:unit": "vitest"}, Deps: []string{"@acme/ui"}},
	}}
}

func TestExpandMakesOneStepPerPackageWithTheScript(t *testing.T) {
	g := port.Gate{Name: "check", Steps: []port.Step{
		{ID: "build", Script: true, Inputs: []string{"src/**", "!src/**/*.md"}, Outputs: []string{"dist/"}, OutputsSet: true},
		{ID: "lint", Script: true, Needs: []string{"build"}},
		{ID: "test:unit", Script: true},
		{ID: "e2e", Run: []string{"playwright test"}, Needs: []string{"build"}},
	}}
	out, err := plan.Expand(g, ws())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	byID := map[string]port.Step{}
	for _, s := range out.Steps {
		ids = append(ids, s.ID)
		byID[s.ID] = s
	}
	want := []string{"@acme/ui#build", "web#build", "@acme/ui#lint", "docs#lint", "web#test:unit", "e2e"}
	if !slices.Equal(ids, want) {
		t.Fatalf("ids %v, want %v", ids, want)
	}
	ui := byID["@acme/ui#build"]
	if ui.Dir != "packages/ui" || ui.Package != "@acme/ui" || ui.Run[0] != "pnpm run build" || ui.Script {
		t.Errorf("ui build %+v", ui)
	}
	if !slices.Equal(ui.Inputs, []string{"packages/ui/src/**", "!packages/ui/src/**/*.md"}) || !slices.Equal(ui.Outputs, []string{"packages/ui/dist/"}) {
		t.Errorf("ui globs %v %v", ui.Inputs, ui.Outputs)
	}
	if got := byID["@acme/ui#lint"].Needs; !slices.Equal(got, []string{"@acme/ui#build"}) {
		t.Errorf("ui lint needs %v", got)
	}
	if got := byID["docs#lint"].Needs; len(got) != 0 {
		t.Errorf("docs lint needs %v, want none: docs has no build script", got)
	}
	if got := byID["e2e"].Needs; !slices.Equal(got, []string{"@acme/ui#build", "web#build"}) {
		t.Errorf("e2e needs %v", got)
	}
	if got := plan.Named(out, "build"); !slices.Equal(got, []string{"@acme/ui#build", "web#build"}) {
		t.Errorf("Named build %v", got)
	}
	if got := plan.Named(out, "web#build"); !slices.Equal(got, []string{"web#build"}) {
		t.Errorf("Named web#build %v", got)
	}
}

func TestWorkspaceInputsDefaultToThePackageAndHonourTurboTokens(t *testing.T) {
	w := port.Workspace{Manager: "npm", Packages: []port.Package{{
		Name: "ui", Dir: "packages/ui", Scripts: map[string]string{"build": "x", "docs": "x", "types": "x", "plain": "x"},
	}}}
	g := port.Gate{Name: "check", Steps: []port.Step{
		{ID: "build", Script: true},
		{ID: "docs", Script: true, Inputs: []string{"$TURBO_DEFAULT$", "!**/*.md"}},
		{ID: "types", Script: true, Inputs: []string{"$TURBO_ROOT$/tsconfig.base.json"}},
		{ID: "plain", Script: true, Inputs: []string{"src/**", "!src/**/*.md"}},
	}}
	out, err := plan.Expand(g, w)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]port.Step{}
	for _, s := range out.Steps {
		byID[s.ID] = s
	}
	if build := byID["ui#build"]; !build.DefaultInputs || build.Inputs != nil {
		t.Fatalf("no inputs: %+v", build)
	}
	if docs := byID["ui#docs"]; !docs.DefaultInputs || !slices.Equal(docs.Inputs, []string{"$TURBO_DEFAULT$", "!packages/ui/**/*.md"}) {
		t.Fatalf("default token: %+v", docs.Inputs)
	}
	if types := byID["ui#types"]; types.DefaultInputs || !slices.Equal(types.Inputs, []string{"tsconfig.base.json"}) {
		t.Fatalf("root token: %+v", types.Inputs)
	}
	if plain := byID["ui#plain"]; plain.DefaultInputs || !slices.Equal(plain.Inputs, []string{"packages/ui/src/**", "!packages/ui/src/**/*.md"}) {
		t.Fatalf("explicit: %+v", plain.Inputs)
	}
	for _, in := range [][]string{{"$TURBO_NOPE$"}, {"../secret"}, {"$TURBO_ROOT$/../secret"}, {"$TURBO_ROOT$/"}} {
		_, err := plan.Expand(port.Gate{Name: "check", Steps: []port.Step{{ID: "build", Script: true, Inputs: in}}}, w)
		if err == nil || !strings.Contains(err.Error(), "fix:") || !strings.Contains(err.Error(), in[0]) {
			t.Errorf("inputs %v: %v", in, err)
		}
	}
	globs, err := plan.AffectInputs(byID["ui#build"])
	if err != nil || !slices.Equal(globs, []string{"packages/ui/**"}) {
		t.Fatalf("watch globs %v %v", globs, err)
	}
}

func TestExpandQuotesAScriptNameAndUsesTheManager(t *testing.T) {
	w := port.Workspace{Manager: "berry", Packages: []port.Package{{Name: "a", Dir: "a", Scripts: map[string]string{"go fast": "x"}}}}
	g := port.Gate{Name: "check", Steps: []port.Step{{ID: "go fast", Script: true}}}
	if _, err := plan.Expand(g, w); err == nil {
		t.Fatal("a task id with a space was accepted")
	}
	w.Packages[0].Scripts = map[string]string{"build": "x"}
	out, err := plan.Expand(port.Gate{Name: "check", Steps: []port.Step{{ID: "build", Script: true}}}, w)
	if err != nil || out.Steps[0].Run[0] != "yarn run build" {
		t.Fatalf("%v %+v", err, out.Steps)
	}
}

func TestExpandWithoutAnyPackageScriptNamesTheFix(t *testing.T) {
	_, err := plan.Expand(port.Gate{Name: "check", Steps: []port.Step{{ID: "deploy", Script: true}}}, ws())
	if err == nil || !strings.Contains(err.Error(), "script named deploy") || !strings.Contains(err.Error(), "fix:") {
		t.Fatalf("err = %v", err)
	}
}

func TestPackageIDsAreCheckedAsPackageNames(t *testing.T) {
	bad := []port.Step{
		{ID: "@a/b/c#build", Package: "@a/b/c", Run: []string{"x"}},
		{ID: "../x#build", Package: "../x", Run: []string{"x"}},
		{ID: "a#b c", Package: "a", Run: []string{"x"}},
		{ID: "b#build", Package: "a", Run: []string{"x"}},
	}
	for _, s := range bad {
		if err := plan.Validate(port.Gate{Name: "check", Steps: []port.Step{s}}); err == nil {
			t.Errorf("%q accepted", s.ID)
		}
	}
}

func TestWithArgsQuotesAndPutsDashDashOnlyBeforeAnNpmScript(t *testing.T) {
	args := []string{"--watch", "a b", "x=1"}
	cases := []struct {
		step port.Step
		want []string
	}{
		{port.Step{Package: "web", Run: []string{"npm run build"}}, []string{"npm run build -- --watch 'a b' 'x=1'"}},
		{port.Step{Package: "web", Run: []string{"pnpm run build"}}, []string{"pnpm run build --watch 'a b' 'x=1'"}},
		{port.Step{Run: []string{"npm run build", "go test ./..."}}, []string{"npm run build --watch 'a b' 'x=1'", "go test ./... --watch 'a b' 'x=1'"}},
		{port.Step{ID: "build", Run: []string{"npm run build"}}, []string{"npm run build -- --watch 'a b' 'x=1'"}},
	}
	for _, tc := range cases {
		before := slices.Clone(tc.step.Run)
		if got := plan.WithArgs(tc.step, args).Run; !slices.Equal(got, tc.want) {
			t.Errorf("%v: got %q, want %q", tc.step.Run, got, tc.want)
		}
		if !slices.Equal(tc.step.Run, before) {
			t.Errorf("WithArgs changed the commands of its argument: %q", tc.step.Run)
		}
	}
}

func dependencyOutputsWorkspace() port.Workspace {
	return port.Workspace{Manager: "pnpm", Packages: []port.Package{
		{Name: "ui", Dir: "packages/ui", Scripts: map[string]string{"build": "tsc", "lint": "eslint .", "check": "tsc --noEmit"}},
		{Name: "web", Dir: "apps/web", Scripts: map[string]string{"build": "next build", "lint": "eslint .", "check": "tsc --noEmit"}, Deps: []string{"ui"}},
	}}
}

func TestDependencyOutputsTakeTheSelectedNeedsOutputsAndPlaceTheGlobsInTheirPackage(t *testing.T) {
	g := port.Gate{Name: "check", Steps: []port.Step{
		{ID: "build", Script: true, Outputs: []string{"dist/**"}, OutputsSet: true},
		{ID: "lint", Script: true},
		{ID: "check", Script: true, Needs: []string{"^build", "lint"}, Deferred: []port.DeferredInput{
			{Mode: port.DeferDependencyOutputs, Globs: []string{"dist/**/*.d.ts"}, From: []string{"^build"}},
		}},
	}}
	out, err := plan.Expand(g, dependencyOutputsWorkspace())
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]port.Step{}
	for _, s := range out.Steps {
		byID[s.ID] = s
	}
	want := []port.DeferredInput{{Mode: port.DeferDependencyOutputs, Globs: []string{"packages/ui/dist/**/*.d.ts"}, From: []string{"ui#build"}, Outputs: byID["ui#build"].Outputs}}
	if got := byID["web#check"].Deferred; !reflect.DeepEqual(got, want) {
		t.Fatalf("web#check deferred %+v, want %+v", got, want)
	}
	if !slices.Contains(byID["web#check"].Needs, "ui#build") || slices.Contains(byID["web#check"].Needs, "web#build") {
		t.Fatalf("needs %q: dependencyOutputs adds no edge", byID["web#check"].Needs)
	}
	if got := byID["ui#check"].Deferred; len(got) != 0 {
		t.Fatalf("ui#check has no dependency to take outputs from, yet deferred %+v", got)
	}
}

func TestDependencyOutputsFromDefaultsToEveryNeedAndRefusesBadSelections(t *testing.T) {
	steps := func(check port.Step) port.Gate {
		return port.Gate{Name: "check", Steps: []port.Step{
			{ID: "build", Script: true, Outputs: []string{"dist/**"}, OutputsSet: true},
			{ID: "lint", Script: true},
			check,
		}}
	}
	all := port.Step{ID: "check", Script: true, Needs: []string{"build"}, Deferred: []port.DeferredInput{{Mode: port.DeferDependencyOutputs, Globs: []string{"dist/**"}}}}
	out, err := plan.Expand(steps(all), dependencyOutputsWorkspace())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range out.Steps {
		if s.ID == "web#check" && (len(s.Deferred) != 1 || !reflect.DeepEqual(s.Deferred[0].From, []string{"web#build"}) || s.Deferred[0].Globs[0] != "apps/web/dist/**") {
			t.Fatalf("default from: %+v", s.Deferred)
		}
	}
	for name, tc := range map[string]struct {
		check port.Step
		want  string
	}{
		"not a need": {port.Step{ID: "check", Script: true, Needs: []string{"lint"}, Deferred: []port.DeferredInput{{Mode: port.DeferDependencyOutputs, Globs: []string{"dist/**"}, From: []string{"build"}}}}, "not one of its dependsOn tasks"},
		"no outputs": {port.Step{ID: "check", Script: true, Needs: []string{"lint"}, Deferred: []port.DeferredInput{{Mode: port.DeferDependencyOutputs, Globs: []string{"dist/**"}}}}, "declares no outputs"},
	} {
		if _, err := plan.Expand(steps(tc.check), dependencyOutputsWorkspace()); !errors.Is(err, port.ErrInvalid) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}

func TestDependencyOutputsOfCommandTasksUseRootGlobs(t *testing.T) {
	g := port.Gate{Name: "check", Steps: []port.Step{
		{ID: "gen", Run: []string{"gen"}, Outputs: []string{"out/**"}, OutputsSet: true},
		{ID: "use", Run: []string{"use"}, Needs: []string{"gen"}, Deferred: []port.DeferredInput{{Mode: port.DeferDependencyOutputs, Globs: []string{"out/*.txt"}}}},
	}}
	out, err := plan.DependencyOutputs(g)
	if err != nil {
		t.Fatal(err)
	}
	want := []port.DeferredInput{{Mode: port.DeferDependencyOutputs, Globs: []string{"out/*.txt"}, From: []string{"gen"}, Outputs: []string{"out/**"}}}
	if got := out.Steps[1].Deferred; !reflect.DeepEqual(got, want) {
		t.Fatalf("deferred %+v, want %+v", got, want)
	}
	if g.Steps[1].Deferred[0].Outputs != nil {
		t.Fatal("DependencyOutputs changed the gate it was given")
	}
}

func TestExpandSingleNamesTasksWithoutAPackageAndRunsTheRootScripts(t *testing.T) {
	g := port.Gate{Name: "check", Steps: []port.Step{
		{ID: "build", Script: true, Needs: []string{"^build", "lint", "gen"}, Inputs: []string{"src/**"}, Outputs: []string{"dist/**"}, OutputsSet: true},
		{ID: "lint", Script: true},
		{ID: "gen", Script: true, Needs: []string{"lint"}},
		{ID: "fmt", Run: []string{"gofmt -l ."}, Needs: []string{"build"}},
	}}
	out, err := plan.ExpandSingle(g, "pnpm", map[string]string{"build": "b", "lint": "l"})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]port.Step{}
	for _, s := range out.Steps {
		byID[s.ID] = s
	}
	b, ok := byID["build"]
	if !ok || len(out.Steps) != 3 || b.Package != "" || b.Dir != "." || !slices.Equal(b.Run, []string{"pnpm run build"}) || !slices.Equal(b.Needs, []string{"lint"}) {
		t.Fatalf("steps %+v", out.Steps)
	}
	if !slices.Equal(b.Inputs, []string{"src/**"}) || !slices.Equal(b.Outputs, []string{"dist/**"}) {
		t.Fatalf("build inputs %q outputs %q", b.Inputs, b.Outputs)
	}
	if !slices.Equal(byID["fmt"].Needs, []string{"build"}) || !slices.Equal(out.Tasks["build"], []string{"build"}) {
		t.Fatalf("fmt %+v tasks %v", byID["fmt"], out.Tasks)
	}
	if _, err := plan.ExpandSingle(port.Gate{Name: "check", Steps: []port.Step{{ID: "build", Script: true, Needs: []string{"web#build"}}}}, "npm", map[string]string{"build": "b"}); err == nil || !strings.Contains(err.Error(), "name the task without package#") {
		t.Fatalf("package task: %v", err)
	}
}
