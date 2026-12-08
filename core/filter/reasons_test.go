package filter_test

import (
	"reflect"
	"testing"

	"github.com/versatile-sh/shinsoku/core/filter"
)

func TestReasonsNameEveryFileAndTheShortestEdgeChain(t *testing.T) {
	files := []string{"packages/d/x.ts", "packages/c/y.ts", "packages/c/z.ts", "README.md"}
	locked := map[string]string{"@acme/ui": "dependencies changed in package-lock.json"}
	got, err := filter.Reasons(diamond(), always, files, locked, []string{"web", "a", "c", "@acme/ui"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]filter.Reason{
		"web": {
			{Kind: filter.ReasonDependency, Package: "@acme/ui", Path: []string{"web", "@acme/ui"}},
			{Kind: filter.ReasonDependency, Package: "c", Path: []string{"web", "a", "c"}},
			{Kind: filter.ReasonDependency, Package: "d", Path: []string{"web", "a", "b", "d"}},
		},
		"a": {
			{Kind: filter.ReasonDependency, Package: "c", Path: []string{"a", "c"}},
			{Kind: filter.ReasonDependency, Package: "d", Path: []string{"a", "b", "d"}},
		},
		"c": {
			{Kind: filter.ReasonFile, File: "packages/c/y.ts"},
			{Kind: filter.ReasonFile, File: "packages/c/z.ts"},
			{Kind: filter.ReasonDependency, Package: "d", Path: []string{"c", "d"}},
		},
		"@acme/ui": {{Kind: filter.ReasonLockfile, Detail: "dependencies changed in package-lock.json"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("reasons\n got %+v\nwant %+v", got, want)
	}
	why, err := filter.Why(diamond(), always, files, locked, []string{"web", "c", "@acme/ui"})
	if err != nil {
		t.Fatal(err)
	}
	wantWhy := map[string]string{"web": "depends on changed @acme/ui, c, d", "c": "changed: packages/c/y.ts, packages/c/z.ts", "@acme/ui": "dependencies changed in package-lock.json"}
	if !reflect.DeepEqual(why, wantWhy) {
		t.Errorf("why %v, want %v", why, wantWhy)
	}
}

func TestReasonsOfAGlobalChangeListEveryGlobalFile(t *testing.T) {
	got, err := filter.Reasons(diamond(), always, []string{"packages/d/x.ts", "shinsoku.json", "turbo.json"}, nil, []string{"d", "web"})
	if err != nil {
		t.Fatal(err)
	}
	global := []filter.Reason{{Kind: filter.ReasonGlobal, File: "shinsoku.json"}, {Kind: filter.ReasonGlobal, File: "turbo.json"}}
	if !reflect.DeepEqual(got, map[string][]filter.Reason{"d": global, "web": global}) {
		t.Errorf("reasons %+v", got)
	}
	if s := filter.Summary(got["d"]); s != "global dependency shinsoku.json changed" {
		t.Errorf("summary %q", s)
	}
}
