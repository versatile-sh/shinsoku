package cache_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/core/cache"
)

func lines(ds []cache.Difference) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = d.Line
	}
	return out
}

func TestEachComponentClassGivesItsOwnDifferenceLine(t *testing.T) {
	cases := map[string]struct {
		change func(*cache.Ingredients)
		flags  string
		class  string
		line   string
	}{
		"a file changed":          {func(i *cache.Ingredients) { i.Inputs[0].Digest = "d9" }, "", cache.ClassFile, "a.go changed"},
		"a file deleted":          {func(i *cache.Ingredients) { i.Inputs = i.Inputs[1:] }, "", cache.ClassFile, "a.go deleted"},
		"a file added":            {func(i *cache.Ingredients) { i.Inputs = append(i.Inputs, cache.File{Path: "c.go", Digest: "d3"}) }, "", cache.ClassFile, "c.go added"},
		"a global file changed":   {func(i *cache.Ingredients) { i.Always[0].Digest = "m9" }, "", cache.ClassGlobal, "global file mise.toml changed"},
		"a declared value":        {func(i *cache.Ingredients) { i.Env = map[string]string{"A": "2"} }, "", cache.ClassVariable, "variable A changed"},
		"a declared name added":   {func(i *cache.Ingredients) { i.Env = map[string]string{"A": "1", "B": "1"} }, "", cache.ClassVariable, "variable B added"},
		"a declared name removed": {func(i *cache.Ingredients) { i.Env = nil }, "", cache.ClassVariable, "variable A removed"},
		"an inherited variable":   {func(i *cache.Ingredients) { i.Inherited = []string{"HOME=/h", "PATH=/other"} }, "", cache.ClassVariable, "variable PATH changed"},
		"an inherited one added":  {func(i *cache.Ingredients) { i.Inherited = append(i.Inherited, "NEW=1") }, "", cache.ClassVariable, "variable NEW added"},
		"a need's key":            {func(i *cache.Ingredients) { i.Needs[0].Key = "k2" }, "", cache.ClassNeed, "need build changed"},
		"a need removed":          {func(i *cache.Ingredients) { i.Needs = nil }, "", cache.ClassNeed, "need build removed"},
		"the command":             {func(i *cache.Ingredients) { i.Command = []string{"go test -race ./..."} }, "", cache.ClassCommand, "command changed"},
		"the flags":               {func(*cache.Ingredients) {}, "other", cache.ClassFlags, "flags changed"},
		"the dir":                 {func(i *cache.Ingredients) { i.Dir = "other" }, "", cache.ClassDir, "dir changed"},
		"the isolation":           {func(i *cache.Ingredients) { i.Isolate = "worktree" }, "", cache.ClassIsolate, "isolate changed"},
		"a tool's output":         {func(i *cache.Ingredients) { i.Tools[0].Digest = "g9" }, "", cache.ClassTool, `tool "go version" changed`},
		"a go module":             {func(i *cache.Ingredients) { i.Modules = []string{"x@v2"} }, "", cache.ClassModule, "go module x@v2 added"},
		"a package":               {func(i *cache.Ingredients) { i.Units = []string{"m/a", "m/b"} }, "", cache.ClassPackage, "package m/b added"},
		"the external closure":    {func(i *cache.Ingredients) { i.External = "e2" }, "", cache.ClassExternal, "external dependencies changed"},
	}
	for name, c := range cases {
		old, now := base(), base()
		old.Env, now.Env = map[string]string{"A": "1"}, map[string]string{"A": "1"}
		c.change(&now)
		diffs := cache.Summarize(now, c.flags).Differences(cache.Summarize(old, ""))
		if !slices.ContainsFunc(diffs, func(d cache.Difference) bool { return d.Class == c.class && d.Line == c.line }) {
			t.Errorf("%s: want %q of class %s in %q", name, c.line, c.class, lines(diffs))
		}
	}
}

func TestNothingChangedSaysNothing(t *testing.T) {
	if diffs := cache.Summarize(base(), "f").Differences(cache.Summarize(base(), "f")); len(diffs) != 0 {
		t.Fatalf("%q", lines(diffs))
	}
}

func TestADefinitionOnlyChangeIsNamedLast(t *testing.T) {
	now := base()
	now.Definition = "def2"
	diffs := cache.Summarize(now, "").Differences(cache.Summarize(base(), ""))
	if len(diffs) != 1 || diffs[0].Class != cache.ClassDefinition {
		t.Fatalf("%q", lines(diffs))
	}
	now.Command = []string{"other"}
	diffs = cache.Summarize(now, "").Differences(cache.Summarize(base(), ""))
	if len(diffs) != 1 || diffs[0].Class != cache.ClassCommand {
		t.Fatalf("the command explains the definition: %q", lines(diffs))
	}
}

func TestComponentsKeepNamesAndDigestsNeverValues(t *testing.T) {
	in := base()
	in.Env = map[string]string{"API_TOKEN": "s3cret-config-value"}
	in.Inherited = []string{"DB_PASSWORD=hunter2-inherited-value", "EMPTY="}
	in.Command = []string{"deploy --key=cmd-secret"}
	c := cache.Summarize(in, "")
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"s3cret-config-value", "hunter2-inherited-value", "cmd-secret"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("the stored components hold %q: %s", leak, raw)
		}
	}
	if _, ok := c.Env["API_TOKEN"]; !ok || c.Inherited["DB_PASSWORD"] == "" {
		t.Fatalf("a variable is kept by name: %+v", c)
	}
	old := cache.Summarize(base(), "")
	for _, d := range c.Differences(old) {
		if strings.Contains(d.Line, "s3cret") || strings.Contains(d.Line, "hunter2") {
			t.Errorf("a difference line holds a value: %q", d.Line)
		}
	}
}

func bigIngredients(n int) cache.Ingredients {
	in := base()
	in.Inputs = make([]cache.File, n)
	for i := range in.Inputs {
		in.Inputs[i] = cache.File{Path: fmt.Sprintf("packages/some/deeply/nested/module/dir%05d/file_%05d.go", i%97, i), Digest: fmt.Sprintf("%064x", i)}
	}
	return in
}

func TestTheStoredComponentsAreBoundedWhateverTheNumberOfFiles(t *testing.T) {
	for _, n := range []int{10, 5_000, 200_000} {
		c := cache.Summarize(bigIngredients(n), "")
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if limit := cache.MaxListedBytes + 8<<10; len(raw) > limit {
			t.Errorf("%d files: %d bytes stored, over the %d budget", n, len(raw), limit)
		}
		if listed := len(c.Inputs) + len(c.Always); listed+c.Unlisted != n+1 {
			t.Errorf("%d files: %d listed and %d unlisted", n, listed, c.Unlisted)
		}
	}
}

func TestAChangeBeyondTheListedFilesIsSaidAsSuch(t *testing.T) {
	old := bigIngredients(200_000)
	now := bigIngredients(200_000)
	now.Inputs[len(now.Inputs)-1].Digest = "ff"
	got := cache.Summarize(now, "").Differences(cache.Summarize(old, ""))
	if len(got) != 1 || !strings.Contains(got[0].Line, "files changed beyond the") {
		t.Fatalf("%q", lines(got))
	}
}

func TestAnExecutableBitIsKeptInTheShortDigest(t *testing.T) {
	old, now := base(), base()
	old.Inputs[0].Digest = strings.Repeat("a", 64)
	now.Inputs[0].Digest = strings.Repeat("a", 64) + "+x"
	got := cache.Summarize(now, "").Differences(cache.Summarize(old, ""))
	if len(got) != 1 || got[0].Line != "a.go changed" {
		t.Fatalf("%q", lines(got))
	}
}
