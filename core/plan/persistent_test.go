package plan_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/core/plan"
	"github.com/versatile-sh/shinsoku/port"
)

func TestATaskThatNeedsAPersistentTaskFailsAtLoad(t *testing.T) {
	g := port.Gate{Name: "check", Steps: []port.Step{
		{ID: "dev", Run: []string{"serve"}, Persistent: true},
		{ID: "e2e", Run: []string{"test"}, Needs: []string{"dev"}},
	}}
	err := plan.Validate(g)
	if err == nil || !strings.Contains(err.Error(), `needs "dev", a persistent task`) {
		t.Fatalf("error %v", err)
	}
}

func TestInteractiveAndInterruptibleNeedPersistent(t *testing.T) {
	for _, s := range []port.Step{
		{ID: "a", Run: []string{"x"}, Interactive: true},
		{ID: "a", Run: []string{"x"}, Interruptible: true},
	} {
		if err := plan.Validate(port.Gate{Name: "check", Steps: []port.Step{s}}); err == nil || !strings.Contains(err.Error(), "not persistent") {
			t.Errorf("%+v: error %v", s, err)
		}
	}
}

func TestWithNamesAKnownTaskOtherThanItself(t *testing.T) {
	for _, with := range []string{"ghost", "dev"} {
		g := port.Gate{Name: "check", Steps: []port.Step{{ID: "dev", Run: []string{"serve"}, Persistent: true, With: []string{with}}}}
		if err := plan.Validate(g); err == nil {
			t.Errorf("with %q accepted", with)
		}
	}
}

func TestSelectBringsTheCompanionsAlong(t *testing.T) {
	g := port.Gate{Name: "check", Steps: []port.Step{
		{ID: "gen", Run: []string{"gen"}},
		{ID: "db", Run: []string{"db"}, Persistent: true, Needs: []string{"gen"}},
		{ID: "web", Run: []string{"web"}, Persistent: true, With: []string{"db"}},
		{ID: "lint", Run: []string{"lint"}},
	}}
	got, err := plan.Select(g, []string{"web"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range got.Steps {
		ids = append(ids, s.ID)
	}
	if !slices.Equal(ids, []string{"gen", "db", "web"}) {
		t.Fatalf("selected %v", ids)
	}
	only, _ := plan.Only(g, []string{"web"})
	if len(only.Steps) != 1 || len(only.Steps[0].With) != 0 {
		t.Fatalf("only %+v", only.Steps)
	}
}

func TestExpandResolvesWithInTheSamePackageAndByName(t *testing.T) {
	w := port.Workspace{Manager: "npm", Packages: []port.Package{
		{Name: "web", Dir: "apps/web", Scripts: map[string]string{"dev": "x", "watch": "x"}},
		{Name: "api", Dir: "apps/api", Scripts: map[string]string{"dev": "x"}},
	}}
	g := port.Gate{Name: "check", Steps: []port.Step{
		{ID: "dev", Script: true, Persistent: true, With: []string{"watch", "api#dev"}},
		{ID: "watch", Script: true, Persistent: true},
	}}
	out, err := plan.Expand(g, w)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range out.Steps {
		if s.ID == "web#dev" && !slices.Equal(s.With, []string{"web#watch", "api#dev"}) {
			t.Errorf("web#dev with %v", s.With)
		}
	}
	g.Steps[0].With = []string{"^watch"}
	if _, err := plan.Expand(g, w); err == nil {
		t.Error("with ^watch accepted")
	}
	g.Steps[0].With = nil
	g.Steps = append(g.Steps, port.Step{ID: "e2e", Script: true, Needs: []string{"api#dev"}})
	w.Packages[0].Scripts["e2e"] = "x"
	if _, err := plan.Expand(g, w); err == nil || !strings.Contains(err.Error(), "persistent") {
		t.Errorf("a need on a persistent package task: %v", err)
	}
}

func TestPersistentCountsTheSteps(t *testing.T) {
	g := port.Gate{Steps: []port.Step{{ID: "a", Persistent: true}, {ID: "b"}, {ID: "c", Persistent: true}}}
	if n := plan.Persistent(g); n != 2 {
		t.Fatalf("count %d", n)
	}
}
