package app

import (
	"reflect"
	"testing"

	"github.com/versatile-sh/shinsoku/core/filter"
	"github.com/versatile-sh/shinsoku/port"
)

func TestTheRunPathBuildsNoReasonsAndQueryGetsTheEdgeChains(t *testing.T) {
	w := port.Workspace{Packages: []port.Package{
		{Name: "a", Dir: "packages/a", Deps: []string{"b"}},
		{Name: "b", Dir: "packages/b", Deps: []string{"c"}},
		{Name: "c", Dir: "packages/c"},
	}}
	env := Env{Environ: []string{"SHINSOKU_SCM_BASE=base"}}
	changes := func(filter.Range) ([]string, error) { return []string{"packages/c/x.ts"}, nil }
	run, err := affectedIn(t.Context(), w, nil, env, changes, false, port.FutureFlags{})
	if err != nil {
		t.Fatal(err)
	}
	if run.reasons != nil {
		t.Errorf("run --affected built reasons it discards: %+v", run.reasons)
	}
	want := map[string]string{"a": "depends on changed c", "b": "depends on changed c", "c": "changed: packages/c/x.ts"}
	if !reflect.DeepEqual(run.why, want) {
		t.Errorf("why %v, want %v", run.why, want)
	}
	query, err := affectedIn(t.Context(), w, nil, env, changes, true, port.FutureFlags{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(query.why, run.why) || !reflect.DeepEqual(query.reasons["a"], []filter.Reason{{Kind: filter.ReasonDependency, Package: "c", Path: []string{"a", "b", "c"}}}) {
		t.Errorf("query why %v reasons %+v", query.why, query.reasons)
	}
}
