package plan_test

import (
	"slices"
	"testing"

	"github.com/versatile-sh/shinsoku/core/plan"
	"github.com/versatile-sh/shinsoku/port"
)

func TestExpandAppliesThePackageDefinitionOverTheRootOne(t *testing.T) {
	w := depsWorkspace()
	for i := range w.Packages {
		if w.Packages[i].Name != "web" {
			continue
		}
		w.Packages[i].Scripts["dev"] = "x"
		w.Packages[i].Tasks = map[string]port.Step{
			"build": {ID: "build", Script: true, Needs: []string{"^build", "a#lint"}, Outputs: []string{"dist/**", ".next/**"}, OutputsSet: true},
			"dev":   {ID: "dev", Script: true, Persistent: true, NoCache: true},
		}
		w.Packages[i].Without = []string{"test"}
	}
	out, err := plan.Expand(depsGate("build", "d#build"), w)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]port.Step{}
	for _, s := range out.Steps {
		byID[s.ID] = s
	}
	build := byID["web#build"]
	if !slices.Equal(slices.Sorted(slices.Values(build.Needs)), []string{"a#build", "a#lint"}) || !slices.Equal(build.Outputs, []string{"apps/web/dist/**", "apps/web/.next/**"}) {
		t.Errorf("web#build %+v", build)
	}
	if _, ok := byID["web#test"]; ok {
		t.Error("web#test exists though the package excludes it")
	}
	if dev, ok := byID["web#dev"]; !ok || !dev.Persistent || dev.Dir != "apps/web" {
		t.Errorf("web#dev %+v", dev)
	}
	if _, ok := byID["a#dev"]; ok {
		t.Error("a task only one package defines runs in another")
	}
	if got := out.Tasks["dev"]; !slices.Equal(got, []string{"web#dev"}) {
		t.Errorf("tasks[dev] %v", got)
	}
	if got := byID["a#build"]; !slices.Equal(slices.Sorted(slices.Values(got.Needs)), []string{"c#build", "d#build"}) {
		t.Errorf("a package without a file keeps the root definition: %+v", got)
	}
}

func TestAnExcludedTaskIsLeftOutOfTheNeedsOfItsDependents(t *testing.T) {
	w := depsWorkspace()
	for i := range w.Packages {
		if w.Packages[i].Name == "d" {
			w.Packages[i].Without = []string{"lint"}
		}
	}
	out, err := plan.Expand(depsGate("build"), w)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range out.Steps {
		if s.ID == "d#lint" || slices.Contains(s.Needs, "d#lint") {
			t.Errorf("%s still reaches the excluded d#lint: %v", s.ID, s.Needs)
		}
	}
}

func TestAPackageTaskWithACommandIsRefused(t *testing.T) {
	w := depsWorkspace()
	w.Packages[0].Tasks = map[string]port.Step{"build": {ID: "build", Run: []string{"make"}}}
	if _, err := plan.Expand(depsGate("build"), w); err == nil {
		t.Fatal("accepted")
	}
}
