package app_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/config/jsonfile"
	"github.com/versatile-sh/shinsoku/config/schemadoc/schematest"
	"github.com/versatile-sh/shinsoku/schema"
)

const schemaURLBase = "https://raw.githubusercontent.com/versatile-sh/shinsoku/main/docs/"

func publishedSchema(t *testing.T, env app.Env, name string) map[string]any {
	t.Helper()
	r := cli(t, env, "schema", name)
	if r.code != app.ExitOK {
		t.Fatalf("schema %s: %d %s", name, r.code, r.stderr)
	}
	return schematest.Decode(t, []byte(r.stdout))
}

func TestPublishedSchemasAreWhatTheBinaryPrints(t *testing.T) {
	env := newEnv(t, t.TempDir())
	for _, name := range []string{"shinsoku.yml", "shinsoku.json"} {
		want := cli(t, env, "schema", name).stdout
		got, err := os.ReadFile(filepath.Join("..", "docs", name+".schema.json"))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("docs/%s.schema.json is stale (fix: shinsoku schema %s > docs/%s.schema.json)", name, name, name)
		}
	}
}

func TestSchemaListsEveryShapeWithItsVersion(t *testing.T) {
	env := newEnv(t, t.TempDir())
	r := cli(t, env, "schema", "--json")
	var list struct {
		Schema int `json:"schema"`
		Shapes []struct {
			Name     string `json:"name"`
			Version  int    `json:"version"`
			Document bool   `json:"document"`
		} `json:"shapes"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &list); err != nil || r.code != app.ExitOK || list.Schema != 1 {
		t.Fatalf("%d %v\n%s%s", r.code, err, r.stdout, r.stderr)
	}
	versions := map[string]int{}
	for _, s := range list.Shapes {
		versions[s.Name] = s.Version
		if got := cli(t, env, "schema", s.Name); s.Document != (got.code == app.ExitOK) {
			t.Errorf("%s: document %t, but schema %s exits %d", s.Name, s.Document, s.Name, got.code)
		}
	}
	for _, name := range []string{"shinsoku.yml", "shinsoku.json", "config-check", "report"} {
		if versions[name] == 0 {
			t.Errorf("schema does not list %s: %v", name, versions)
		}
	}
	if versions["report"] != schema.Version {
		t.Errorf("report is listed as v%d, and schema.Version is %d", versions["report"], schema.Version)
	}
	text := cli(t, env, "schema")
	if text.code != app.ExitOK || !strings.Contains(text.stdout, "config-check") || !strings.Contains(text.stdout, "v1") {
		t.Errorf("%d %s", text.code, text.stdout)
	}
	if r := cli(t, env, "schema", "nope"); r.code != app.ExitUsage || !strings.Contains(r.stderr, "known: shinsoku.yml") {
		t.Errorf("%d %s", r.code, r.stderr)
	}
}

func TestConfigCheckJSONHasTheVersionedShapeThatSchemaPublishes(t *testing.T) {
	doc := publishedSchema(t, newEnv(t, t.TempDir()), "config-check")
	for name, dir := range map[string]string{"ok": setup(t), "invalid": func() string {
		d := t.TempDir()
		writeFile(t, d, "shinsoku.yml", twoUnknownKeys)
		return d
	}(), "none": t.TempDir()} {
		r := cli(t, newEnv(t, dir), "config", "check", "--json")
		var v any
		if err := json.Unmarshal([]byte(r.stdout), &v); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, r.stdout)
		}
		if problems := schematest.Validate(doc, v, false); len(problems) > 0 {
			t.Errorf("%s: %v\n%s", name, problems, r.stdout)
		}
		if got := v.(map[string]any)["schema"]; got != float64(1) {
			t.Errorf("%s: schema %v", name, got)
		}
	}
}

func readmeBlocks(t *testing.T, lang string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	var blocks []string
	var cur []string
	in := false
	for _, line := range strings.Split(string(data), "\n") {
		switch {
		case !in && line == "```"+lang:
			in, cur = true, nil
		case in && line == "```":
			in = false
			blocks = append(blocks, strings.Join(cur, "\n")+"\n")
		case in:
			cur = append(cur, line)
		}
	}
	return blocks
}

func TestEveryConfigurationSnippetOfTheReadmeValidates(t *testing.T) {
	env := newEnv(t, t.TempDir())
	ymlSchema, jsonSchema := publishedSchema(t, env, "shinsoku.yml"), publishedSchema(t, env, "shinsoku.json")
	top := jsonSchema["properties"].(map[string]any)
	var yml, whole, fragments int
	for _, block := range readmeBlocks(t, "yaml") {
		if !configHead.MatchString(block) {
			continue
		}
		yml++
		if problems := schematest.Validate(ymlSchema, schematest.FromYAML(t, []byte(block)), false); len(problems) > 0 {
			t.Errorf("yaml snippet:\n%s\n%v", block, problems)
		}
		dir := t.TempDir()
		writeFile(t, dir, "shinsoku.yml", block)
		if r := cli(t, newEnv(t, dir), "config", "check"); r.code != app.ExitOK {
			t.Errorf("config check refuses the yaml snippet:\n%s\n%s", block, r.stdout)
		}
	}
	for _, block := range readmeBlocks(t, "json") {
		plain, err := jsonfile.JSONC([]byte(block))
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err := json.Unmarshal(plain, &v); err != nil {
			t.Fatalf("json snippet: %v\n%s", err, block)
		}
		if len(v) == 0 || slices.ContainsFunc(keysOf(v), func(k string) bool { _, ok := top[k]; return !ok }) {
			continue
		}
		_, hasTasks := v["tasks"]
		if hasTasks {
			whole++
		} else {
			fragments++
		}
		if problems := schematest.Validate(jsonSchema, v, !hasTasks); len(problems) > 0 {
			t.Errorf("json snippet:\n%s\n%v", block, problems)
		}
		if hasTasks {
			dir := t.TempDir()
			writeFile(t, dir, "shinsoku.json", block)
			if r := cli(t, newEnv(t, dir), "config", "check"); r.code != app.ExitOK {
				t.Errorf("config check refuses the json snippet:\n%s\n%s", block, r.stdout)
			}
		}
	}
	if yml == 0 || whole+fragments == 0 {
		t.Fatalf("the README holds %d yaml and %d json configuration snippets", yml, whole+fragments)
	}
}

var configHead = regexp.MustCompile(`^(#[^\n]*\n)*version:`)

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestEveryInitOutputValidatesAndPointsAtItsSchema(t *testing.T) {
	for _, format := range []string{"yml", "json"} {
		for _, from := range []string{"", "fake:ci"} {
			dir := t.TempDir()
			env := newEnv(t, dir)
			env.Registry.Sources["fake"] = fakeSource{}
			args := []string{"init", "--format", format}
			if from != "" {
				args = append(args, "--from", from)
			}
			if r := cli(t, env, args...); r.code != app.ExitOK {
				t.Fatalf("%v: %d %s%s", args, r.code, r.stdout, r.stderr)
			}
			name := "shinsoku." + format
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			doc := publishedSchema(t, env, name)
			url := schemaURLBase + name + ".schema.json"
			var v any
			if format == "yml" {
				if first, _, _ := strings.Cut(string(data), "\n"); first != "# yaml-language-server: $schema="+url {
					t.Errorf("%v: first line %q", args, first)
				}
				v = schematest.FromYAML(t, data)
			} else {
				if err := json.Unmarshal(data, &v); err != nil {
					t.Fatalf("%v: %v\n%s", args, err, data)
				}
				if got := v.(map[string]any)["$schema"]; got != url {
					t.Errorf("%v: $schema %v", args, got)
				}
			}
			if problems := schematest.Validate(doc, v, false); len(problems) > 0 {
				t.Errorf("%v: %v\n%s", args, problems, data)
			}
			if r := cli(t, env, "config", "check"); r.code != app.ExitOK {
				t.Errorf("%v: config check: %s", args, r.stdout)
			}
		}
	}
}
