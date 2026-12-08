package generate_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/versatile-sh/shinsoku/generate"
)

func component() fstest.MapFS {
	return fstest.MapFS{
		"generator.json":                            {Data: []byte(`{"description":"a component","destination":"packages/{{ pkg }}/src","prompts":[{"name":"name","message":"the component","required":true},{"name":"pkg","default":"ui"}]}`)},
		"{{ name | kebab }}/index.ts.tmpl":          {Data: []byte("export const {{ name | camel }} = '{{ pkg }}'\n")},
		"{{ name | kebab }}/raw.txt":                {Data: []byte("{{ not expanded }}\n")},
		"{{ name | kebab }}/run.sh":                 {Data: []byte("#!/bin/sh\n"), Mode: 0o755},
		"{{ name | kebab }}/{{ name | pascal }}.md": {Data: []byte("doc\n")},
	}
}

func load(t *testing.T, fsys fstest.MapFS) generate.Generator {
	t.Helper()
	g, err := generate.Load(fsys, "component")
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestRenderRendersPathsAndOnlyTmplContents(t *testing.T) {
	g := load(t, component())
	values, err := g.Values(map[string]string{"name": "DatePicker"})
	if err != nil {
		t.Fatal(err)
	}
	files, err := g.Render("", values)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]generate.File{}
	for _, f := range files {
		got[f.Path] = f
	}
	want := map[string]string{
		"packages/ui/src/date-picker/index.ts":      "export const datePicker = 'ui'\n",
		"packages/ui/src/date-picker/raw.txt":       "{{ not expanded }}\n",
		"packages/ui/src/date-picker/run.sh":        "#!/bin/sh\n",
		"packages/ui/src/date-picker/DatePicker.md": "doc\n",
	}
	if len(got) != len(want) {
		t.Fatalf("files %v", files)
	}
	for p, body := range want {
		if string(got[p].Data) != body {
			t.Errorf("%s = %q, want %q", p, got[p].Data, body)
		}
	}
	if got["packages/ui/src/date-picker/run.sh"].Mode&0o111 == 0 {
		t.Error("the executable bit of run.sh was lost")
	}
}

func TestADestinationFlagWinsOverTheGeneratorDestination(t *testing.T) {
	g := load(t, component())
	values, _ := g.Values(map[string]string{"name": "x"})
	files, err := g.Render("apps/web", values)
	if err != nil || !strings.HasPrefix(files[0].Path, "apps/web/x/") {
		t.Fatalf("%v %v", files, err)
	}
}

func TestValuesNameTheMissingAndTheUnknownFlags(t *testing.T) {
	g := load(t, component())
	if _, err := g.Values(nil); err == nil || !strings.Contains(err.Error(), "--name (the component)") {
		t.Fatalf("missing: %v", err)
	}
	if _, err := g.Values(map[string]string{"name": "a", "colour": "red"}); err == nil || !strings.Contains(err.Error(), `"colour"`) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestLoadRefusesUnknownKeysAndReservedPrompts(t *testing.T) {
	for name, manifest := range map[string]string{
		"unknown key": `{"prompt":[]}`,
		"reserved":    `{"prompts":[{"name":"force"}]}`,
		"bad name":    `{"prompts":[{"name":"my-name"}]}`,
		"twice":       `{"prompts":[{"name":"a"},{"name":"a"}]}`,
	} {
		if _, err := generate.Load(fstest.MapFS{"generator.json": {Data: []byte(manifest)}}, "g"); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}

func TestAMissingKeyInATemplateIsAnError(t *testing.T) {
	g := load(t, fstest.MapFS{"generator.json": {Data: []byte(`{}`)}, "a.tmpl": {Data: []byte("{{ nope }}")}})
	if _, err := g.Render("", map[string]string{}); err == nil {
		t.Fatal("rendered a missing key")
	}
}

func TestAPathThatLeavesTheDestinationIsRefused(t *testing.T) {
	for p, x := range map[string]string{"{{ x }}/a": "..", "{{ x }}a": "/"} {
		g := load(t, fstest.MapFS{"generator.json": {Data: []byte(`{"prompts":[{"name":"x"}]}`)}, p: {Data: []byte("a")}})
		if _, err := g.Render("", map[string]string{"x": x}); err == nil {
			t.Errorf("%s with x=%q rendered outside the destination", p, x)
		}
	}
	g := load(t, component())
	values, _ := g.Values(map[string]string{"name": "a"})
	if _, err := g.Render("../out", values); err == nil {
		t.Error("a destination with .. was accepted")
	}
}

func TestWriteWritesNothingWhenOneFileExists(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	files := []generate.File{{Path: "new/a.txt", Data: []byte("a"), Mode: 0o644}, {Path: "b.txt", Data: []byte("b"), Mode: 0o644}}
	if err := generate.Write(root, files, false); !errors.Is(err, generate.ErrExists) {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "new")); err == nil {
		t.Fatal("a file was written before the conflict was found")
	}
	if err := generate.Write(root, files, true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "b.txt")); string(b) != "b" {
		t.Fatalf("force left %q", b)
	}
}

func TestWriteDoesNotFollowASymlinkOutOfTheRoot(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := generate.Write(root, []generate.File{{Path: "link/a.txt", Data: []byte("a"), Mode: 0o644}}, false); err == nil {
		t.Fatal("wrote through a symlink out of the root")
	}
	if _, err := os.Stat(filepath.Join(outside, "a.txt")); err == nil {
		t.Fatal("a file landed outside the root")
	}
}

func TestCaseFunctions(t *testing.T) {
	for in, want := range map[string][4]string{
		"date picker": {"date-picker", "date_picker", "datePicker", "DatePicker"},
		"HTTPServer":  {"http-server", "http_server", "httpServer", "HttpServer"},
		"my_app2":     {"my-app2", "my_app2", "myApp2", "MyApp2"},
	} {
		got := [4]string{}
		for i, f := range []string{"kebab", "snake", "camel", "pascal"} {
			got[i] = generate.Filters[f](in)
		}
		if got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}

func TestExpandReplacesPlaceholdersAndFilters(t *testing.T) {
	got, err := generate.Expand("a {{name}} b {{ name | kebab | upper }} {{  name|pascal }} {", map[string]string{"name": "date picker"})
	if err != nil || got != "a date picker b DATE-PICKER DatePicker {" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestExpandNamesEveryUnknownPlaceholderAndFilter(t *testing.T) {
	_, err := generate.Expand("{{ nope }} {{ name | shout }} {{ other }}", map[string]string{"name": "x"})
	for _, want := range []string{"{{ nope }}", "{{ other }}", `"shout"`, "values: name"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v does not name %s", err, want)
		}
	}
	if _, err := generate.Expand("a {{ name", map[string]string{"name": "x"}); err == nil {
		t.Error("an unclosed {{ was accepted")
	}
}

func TestWriteWritesNothingWhenAPlannedFolderIsAFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "b"), []byte("a file"), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	files := []generate.File{{Path: "a.txt", Data: []byte("a"), Mode: 0o644}, {Path: "b/c.txt", Data: []byte("c"), Mode: 0o644}}
	for _, force := range []bool{false, true} {
		if err := generate.Write(root, files, force); !errors.Is(err, generate.ErrExists) || !strings.Contains(err.Error(), "b (a file where a folder goes)") {
			t.Fatalf("force %v: %v", force, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "a.txt")); err == nil {
			t.Fatalf("force %v: a.txt was written before the conflict stopped the plan", force)
		}
	}
}

func TestForceDoesNotReplaceAFolderWithAFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	files := []generate.File{{Path: "a.txt", Data: []byte("a"), Mode: 0o644}, {Path: "x", Data: []byte("x"), Mode: 0o644}}
	if err := generate.Write(root, files, true); !errors.Is(err, generate.ErrExists) || !strings.Contains(err.Error(), "x (a folder where a file goes)") {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.txt")); err == nil {
		t.Fatal("a.txt was written before the conflict stopped the plan")
	}
}

func TestWriteRefusesAPlanThatClashesWithItself(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for want, files := range map[string][]generate.File{
		"a (a file where a folder goes)": {{Path: "a", Mode: 0o644}, {Path: "a/b", Mode: 0o644}},
		"x (planned twice)":              {{Path: "x", Mode: 0o644}, {Path: "x", Mode: 0o644}},
	} {
		if err := generate.Write(root, files, true); !errors.Is(err, generate.ErrExists) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	if left, _ := os.ReadDir(root.Name()); len(left) != 0 {
		t.Fatalf("a refused plan left %v", left)
	}
}
