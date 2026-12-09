package filter_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/core/filter"
	"github.com/versatile-sh/shinsoku/port"
)

func diamond() port.Workspace {
	return port.Workspace{Manager: "npm", Packages: []port.Package{
		{Name: "a", Dir: "packages/a", Deps: []string{"b", "c"}},
		{Name: "b", Dir: "packages/b", Deps: []string{"d"}},
		{Name: "c", Dir: "packages/c", Deps: []string{"d"}},
		{Name: "d", Dir: "packages/d"},
		{Name: "@acme/ui", Dir: "libs/ui"},
		{Name: "web", Dir: "apps/web", Deps: []string{"a", "@acme/ui"}},
	}}
}

func changes(files map[string][]string) filter.Changes {
	return func(r filter.Range) ([]string, error) {
		key := r.From
		if r.To != "" {
			key += "..." + r.To
		}
		f, ok := files[key]
		if !ok {
			return nil, errors.New("no such range " + key)
		}
		return f, nil
	}
}

var always = []string{"turbo.json", "shinsoku.json"}

func TestSelect(t *testing.T) {
	touched := changes(map[string][]string{
		"HEAD~1":       {"packages/d/x.txt"},
		"main...HEAD":  {"packages/b/index.js", "README.md"},
		"HEAD":         {"apps/web/page.js", "packages/c/a.js"},
		"none":         {"README.md"},
		"rename":       {"packages/d/old.js", "packages/c/new.js"},
		"global":       {"turbo.json"},
		"nested":       {"packages/a/deep/er/file.js"},
		"libs":         {"libs/ui/button.js"},
		"main...other": {"libs/ui/button.js", "packages/d/z"},
	})
	cases := []struct {
		name string
		sel  []string
		want []string
	}{
		{"name", []string{"web"}, []string{"web"}},
		{"scoped name", []string{"@acme/ui"}, []string{"@acme/ui"}},
		{"union", []string{"a", "d"}, []string{"a", "d"}},
		{"glob scope", []string{"@acme/*"}, []string{"@acme/ui"}},
		{"glob suffix", []string{"*b"}, []string{"b", "web"}},
		{"glob no match", []string{"@none/*"}, nil},
		{"dependencies", []string{"a..."}, []string{"a", "b", "c", "d"}},
		{"dependencies without self", []string{"a^..."}, []string{"b", "c", "d"}},
		{"dependents", []string{"...d"}, []string{"a", "b", "c", "d", "web"}},
		{"dependents without self", []string{"...^d"}, []string{"a", "b", "c", "web"}},
		{"leaf has no dependents without self", []string{"...^web"}, nil},
		{"dependents and dependencies", []string{"...b..."}, []string{"@acme/ui", "a", "b", "c", "d", "web"}},
		{"directory glob", []string{"./packages/*"}, []string{"a", "b", "c", "d"}},
		{"braced directory", []string{"{./apps/*}"}, []string{"web"}},
		{"directory dependents", []string{"...{./packages/d}"}, []string{"a", "b", "c", "d", "web"}},
		{"directory with name narrows", []string{"a{./packages/*}"}, []string{"a"}},
		{"directory with name misses", []string{"a{./apps/*}"}, nil},
		{"exclusion only starts from all", []string{"!web"}, []string{"@acme/ui", "a", "b", "c", "d"}},
		{"exclusion subtracts", []string{"./packages/*", "!./packages/d"}, []string{"a", "b", "c"}},
		{"exclusion with dependencies", []string{"!a..."}, []string{"@acme/ui", "web"}},
		{"exclusion before include", []string{"!d", "...d"}, []string{"a", "b", "c", "web"}},
		{"changed since a commit", []string{"[HEAD~1]"}, []string{"d"}},
		{"changed in a range", []string{"[main...HEAD]"}, []string{"b"}},
		{"changed and uncommitted", []string{"[HEAD]"}, []string{"c", "web"}},
		{"nothing changed", []string{"[none]"}, nil},
		{"rename counts both paths", []string{"[rename]"}, []string{"c", "d"}},
		{"nested file", []string{"[nested]"}, []string{"a"}},
		{"changed dependents", []string{"...[HEAD~1]"}, []string{"a", "b", "c", "d", "web"}},
		{"changed dependents without self", []string{"...^[HEAD~1]"}, []string{"a", "b", "c", "web"}},
		{"changed dependencies", []string{"[main...HEAD]..."}, []string{"b", "d"}},
		{"changed within a directory", []string{"{./libs/*}[main...other]"}, []string{"@acme/ui"}},
		{"changed excluded", []string{"...d", "![main...HEAD]"}, []string{"a", "c", "d", "web"}},
		{"global dependency reaches all", []string{"[global]"}, []string{"@acme/ui", "a", "b", "c", "d", "web"}},
		{"dependents of a library change", []string{"...[libs]"}, []string{"@acme/ui", "web"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sels []filter.Selector
			for _, raw := range tc.sel {
				s, err := filter.Parse(raw)
				if err != nil {
					t.Fatal(err)
				}
				sels = append(sels, s)
			}
			got, notes, err := filter.Select(diamond(), always, sels, touched, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(notes) != 0 {
				t.Errorf("notes %v", notes)
			}
			if !reflect.DeepEqual(got, tc.want) && (len(got) > 0 || len(tc.want) > 0) {
				t.Errorf("%v selects %v, want %v", tc.sel, got, tc.want)
			}
		})
	}
}

func TestSelectNoSelectorsChoosesEveryPackage(t *testing.T) {
	got, _, err := filter.Select(diamond(), always, nil, nil, nil)
	if err != nil || len(got) != 6 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestSelectUnknownNameNamesTheFix(t *testing.T) {
	s, _ := filter.Parse("nope")
	_, _, err := filter.Select(diamond(), always, []filter.Selector{s}, nil, nil)
	var syn filter.SyntaxError
	if !errors.As(err, &syn) || !strings.Contains(err.Error(), "fix: use one of") {
		t.Fatalf("err %v", err)
	}
}

func TestSelectShallowCloneCountsEveryPackageChanged(t *testing.T) {
	s, _ := filter.Parse("[main...HEAD]")
	got, notes, err := filter.Select(diamond(), always, []filter.Selector{s}, func(filter.Range) ([]string, error) {
		return nil, port.ErrShallow
	}, nil)
	if err != nil || len(got) != 6 || len(notes) != 1 || !strings.Contains(notes[0], "every package counts as changed") {
		t.Fatalf("got %v notes %v err %v", got, notes, err)
	}
}

func TestSelectAsksEachRangeOnce(t *testing.T) {
	calls := 0
	s1, _ := filter.Parse("[HEAD~1]")
	s2, _ := filter.Parse("...[HEAD~1]")
	_, _, err := filter.Select(diamond(), always, []filter.Selector{s1, s2}, func(filter.Range) ([]string, error) {
		calls++
		return nil, nil
	}, nil)
	if err != nil || calls != 1 {
		t.Fatalf("calls %d err %v", calls, err)
	}
}

func TestParse(t *testing.T) {
	good := map[string]filter.Selector{
		"web":                   {Name: "web"},
		"!web":                  {Name: "web", Exclude: true},
		"...web":                {Name: "web", Dependents: true},
		"web...":                {Name: "web", Dependencies: true},
		"...^web":               {Name: "web", Dependents: true, ExcludeSelf: true},
		"web^...":               {Name: "web", Dependencies: true, ExcludeSelf: true},
		"./apps/*":              {Dir: "apps/*"},
		"{./apps/web}":          {Dir: "apps/web"},
		"web{./apps/*}":         {Name: "web", Dir: "apps/*"},
		"[HEAD^1]":              {Range: &filter.Range{From: "HEAD^1"}},
		"[main...HEAD]":         {Range: &filter.Range{From: "main", To: "HEAD"}},
		"...{./libs/ui}[a...b]": {Dir: "libs/ui", Dependents: true, Range: &filter.Range{From: "a", To: "b"}},
		"@acme/*":               {Name: "@acme/*"},
		"!...[main...HEAD]...":  {Exclude: true, Dependents: true, Dependencies: true, Range: &filter.Range{From: "main", To: "HEAD"}},
	}
	for raw, want := range good {
		got, err := filter.Parse(raw)
		if err != nil {
			t.Errorf("%q: %v", raw, err)
			continue
		}
		got.Raw = ""
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q parsed as %+v, want %+v", raw, got, want)
		}
	}
	for _, raw := range []string{"", "!", "...", "[]", "[main...]", "[...HEAD]", "web]", "web}", "{}", "^web", "...^", "a...b", "a[b", "web...x", "^a^..."} {
		_, err := filter.Parse(raw)
		var syn filter.SyntaxError
		if !errors.As(err, &syn) || !strings.Contains(err.Error(), "fix:") {
			t.Errorf("%q: err %v, want a syntax error with a fix", raw, err)
		}
	}
}

func TestWhy(t *testing.T) {
	names := []string{"@acme/ui", "a", "b", "d", "web"}
	files := []string{"packages/d/1", "packages/d/2", "packages/d/3", "packages/d/4", "libs/ui/x"}
	got, err := filter.Why(diamond(), always, files, nil, names)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"d":        "changed: packages/d/1, packages/d/2, packages/d/3 (+1 more)",
		"@acme/ui": "changed: libs/ui/x",
		"b":        "depends on changed d",
		"a":        "depends on changed d",
		"web":      "depends on changed @acme/ui, d",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	got, err = filter.Why(diamond(), always, []string{"turbo.json"}, nil, []string{"a"})
	if err != nil || got["a"] != "global dependency turbo.json changed" {
		t.Errorf("global: %v %v", got, err)
	}
}

func TestLockedPackagesCountAsChanged(t *testing.T) {
	s, _ := filter.Parse("...[HEAD~1]")
	locked := map[string]string{"c": "dependencies changed in package-lock.json"}
	got, _, err := filter.Select(diamond(), always, []filter.Selector{s}, func(filter.Range) ([]string, error) {
		return []string{"package-lock.json"}, nil
	}, func(r filter.Range, files []string) (map[string]string, error) {
		if r.From != "HEAD~1" || !reflect.DeepEqual(files, []string{"package-lock.json"}) {
			t.Errorf("asked %+v %v", r, files)
		}
		return locked, nil
	})
	if err != nil || !reflect.DeepEqual(got, []string{"a", "c", "web"}) {
		t.Fatalf("got %v err %v", got, err)
	}
	why, err := filter.Why(diamond(), always, []string{"package-lock.json"}, locked, got)
	want := map[string]string{"c": locked["c"], "a": "depends on changed c", "web": "depends on changed c"}
	if err != nil || !reflect.DeepEqual(why, want) {
		t.Errorf("why %v err %v", why, err)
	}
}

func TestLockedErrorStopsTheSelection(t *testing.T) {
	s, _ := filter.Parse("[HEAD~1]")
	_, _, err := filter.Select(diamond(), always, []filter.Selector{s}, func(filter.Range) ([]string, error) {
		return []string{"package-lock.json"}, nil
	}, func(filter.Range, []string) (map[string]string, error) {
		return nil, errors.New("boom")
	})
	if err == nil || err.Error() != "boom" {
		t.Errorf("err %v", err)
	}
}

func TestParseTaskSelectors(t *testing.T) {
	good := map[string]filter.Selector{
		"tag:web":                   {Tag: "web"},
		"!tag:web":                  {Tag: "web", Exclude: true},
		"...tag:web":                {Tag: "web", Dependents: true},
		"tag:web...":                {Tag: "web", Dependencies: true},
		"tag:web^...":               {Tag: "web", Dependencies: true, ExcludeSelf: true},
		`tag:"a...b"`:               {Tag: "a...b"},
		`tag:"x"{./apps/*}[main]`:   {Tag: "x", Dir: "apps/*", Range: &filter.Range{From: "main"}},
		"tag:x{./apps/*}":           {Tag: "x", Dir: "apps/*"},
		"web#build":                 {Task: "web#build"},
		"...web#build":              {Task: "web#build", Dependents: true},
		"!web#build":                {Task: "web#build", Exclude: true},
		`...tag:"Label With Space"`: {Tag: "Label With Space", Dependents: true},
	}
	for raw, want := range good {
		got, err := filter.Parse(raw)
		if err != nil {
			t.Errorf("%q: %v", raw, err)
			continue
		}
		got.Raw = ""
		if !reflect.DeepEqual(got, want) || !got.TaskLevel() {
			t.Errorf("%q parsed as %+v, want %+v", raw, got, want)
		}
	}
	for _, raw := range []string{"tag:", `tag:""`, `tag:"x`, `tag:"x"y`, "web#build{./a}", "web#build[main]", "tag:x^", "tag:a^b", `tag:a"b`} {
		_, err := filter.Parse(raw)
		var syn filter.SyntaxError
		if !errors.As(err, &syn) || !strings.Contains(err.Error(), "fix:") {
			t.Errorf("%q: err %v, want a syntax error with a fix", raw, err)
		}
	}
}
