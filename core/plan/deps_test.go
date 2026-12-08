package plan_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/core/plan"
	"github.com/versatile-sh/shinsoku/port"
)

func depsWorkspace() port.Workspace {
	s := func(names ...string) map[string]string {
		m := map[string]string{}
		for _, n := range names {
			m[n] = "x"
		}
		return m
	}
	return port.Workspace{Manager: "npm", Packages: []port.Package{
		{Name: "a", Dir: "packages/a", Scripts: s("build", "lint"), Deps: []string{"b", "c"}},
		{Name: "b", Dir: "packages/b", Scripts: s("lint"), Deps: []string{"d"}},
		{Name: "c", Dir: "packages/c", Scripts: s("build", "test"), Deps: []string{"d"}},
		{Name: "d", Dir: "packages/d", Scripts: s("build", "lint")},
		{Name: "web", Dir: "apps/web", Scripts: s("build", "lint", "test"), Deps: []string{"a"}},
	}}
}

func depsGate(lint ...string) port.Gate {
	return port.Gate{Name: "check", Steps: []port.Step{
		{ID: "build", Script: true, Needs: []string{"^build"}},
		{ID: "lint", Script: true, Needs: lint},
		{ID: "test", Script: true, Needs: []string{"^lint", "lint"}},
	}}
}

func needsOf(g port.Gate) map[string][]string {
	out := map[string][]string{}
	for _, s := range g.Steps {
		out[s.ID] = slices.Sorted(slices.Values(s.Needs))
	}
	return out
}

func TestExpandFollowsTheTaskGraphOfTurborepo(t *testing.T) {
	out, err := plan.Expand(depsGate("build", "d#build"), depsWorkspace())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"a#build":   {"c#build", "d#build"},
		"a#lint":    {"a#build", "d#build"},
		"b#lint":    {"d#build"},
		"c#build":   {"d#build"},
		"c#test":    {"c#build", "d#build", "d#lint"},
		"d#build":   nil,
		"d#lint":    {"d#build"},
		"web#build": {"a#build"},
		"web#lint":  {"d#build", "web#build"},
		"web#test":  {"a#lint", "web#lint"},
	}
	if got := needsOf(out); !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("needs\n got %v\nwant %v", got, want)
	}
	sel, err := plan.Select(out, plan.Named(out, "test"))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(sel.Steps); got != 10 {
		t.Errorf("run test keeps %d steps, want all 10 it reaches", got)
	}
}

func TestExpandRejectsWhatNamesNothing(t *testing.T) {
	cases := map[string]struct {
		g    port.Gate
		want string
	}{
		"unknown package": {depsGate("zz#build"), `no workspace package is named "zz"`},
		"unknown task":    {depsGate("d#nope"), `"nope" is not a task without command`},
		"unknown ^task":   {depsGate("^nope"), `"nope" is not a task without command`},
		"^ on a command": {port.Gate{Name: "check", Steps: []port.Step{
			{ID: "build", Script: true},
			{ID: "e2e", Run: []string{"x"}, Needs: []string{"^build"}},
		}}, "belongs to no package"},
		"no package task": {port.Gate{Name: "check", Steps: []port.Step{
			{ID: "e2e", Run: []string{"x"}, Needs: []string{"web#build"}},
		}}, "no task of this file runs a package script"},
	}
	for name, c := range cases {
		_, err := plan.Expand(c.g, depsWorkspace())
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "fix:") {
			t.Errorf("%s: err = %v, want %q and a fix", name, err, c.want)
		}
	}
}

func TestACommandTaskMayNeedOnePackageTask(t *testing.T) {
	g := port.Gate{Name: "check", Steps: []port.Step{
		{ID: "build", Script: true, Needs: []string{"^build"}},
		{ID: "e2e", Run: []string{"x"}, Needs: []string{"web#build"}},
	}}
	out, err := plan.Expand(g, depsWorkspace())
	if err != nil {
		t.Fatal(err)
	}
	if got := needsOf(out)["e2e"]; !slices.Equal(got, []string{"web#build"}) {
		t.Errorf("e2e needs %v", got)
	}
}

func TestFileValidationLeavesWorkspaceNeedsToExpand(t *testing.T) {
	if err := plan.ValidateFile(depsGate("d#build")); err != nil {
		t.Fatal(err)
	}
	cycle := port.Gate{Name: "check", Steps: []port.Step{{ID: "a", Script: true, Needs: []string{"b"}}, {ID: "b", Script: true, Needs: []string{"a", "^a"}}}}
	if err := plan.ValidateFile(cycle); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Errorf("same-package cycle: %v", err)
	}
}
