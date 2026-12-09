package yamlfile_test

import (
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/versatile-sh/shinsoku/config/schemadoc/schematest"
	"github.com/versatile-sh/shinsoku/config/yamlfile"
	"github.com/versatile-sh/shinsoku/port"
)

func TestSchemaListsTheKeysTheLoaderTakesAndNoOthers(t *testing.T) {
	schema := schematest.Decode(t, yamlfile.Schema())
	build := func(path []string, leaf map[string]any) []byte {
		data, err := yaml.Marshal(schematest.Nest(path, leaf))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	parse := func(data []byte) string {
		if _, err := yamlfile.Parse(yamlfile.Name, data); err != nil {
			return err.Error()
		}
		return ""
	}
	schematest.CheckLoader(t, schema, build, parse)
	if locations := schematest.Locations(schema); len(locations) < 5 {
		t.Fatalf("the schema walk found %d objects", len(locations))
	}
}

func TestSchemaDescribesEveryKey(t *testing.T) {
	if missing := schematest.Undescribed(schematest.Decode(t, yamlfile.Schema())); len(missing) > 0 {
		t.Fatalf("keys without a description: %v", missing)
	}
}

func TestSchemaAcceptsWhatTheLoaderWritesAndReads(t *testing.T) {
	schema := schematest.Decode(t, yamlfile.Schema())
	cfg, err := yamlfile.Parse(yamlfile.Name, []byte(example))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := yamlfile.Encode(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for name, doc := range map[string][]byte{"example": []byte(example), "encoded": encoded, "starter": yamlfile.Starter()} {
		if problems := schematest.Validate(schema, schematest.FromYAML(t, doc), false); len(problems) > 0 {
			t.Errorf("%s: %v", name, problems)
		}
	}
	gate := port.Gate{Name: "check", Steps: []port.Step{{ID: "a", Run: []string{"x"}, OutputsSet: true, NoCache: true, Go: &port.GoTask{}}}}
	every, err := yamlfile.Encode(port.Config{UI: "stream", Gates: []port.Gate{gate}})
	if err != nil {
		t.Fatal(err)
	}
	if problems := schematest.Validate(schema, schematest.FromYAML(t, every), false); len(problems) > 0 {
		t.Errorf("every optional shape: %v\n%s", problems, every)
	}
}

func TestSchemaRefusesWhatTheLoaderRefuses(t *testing.T) {
	schema := schematest.Decode(t, yamlfile.Schema())
	for name, doc := range map[string]string{
		"version two":          "version: 2\ngates:\n  check:\n    steps:\n      - {id: a, run: x}\n",
		"no gates":             "version: 1\n",
		"a step with no id":    "version: 1\ngates:\n  check:\n    steps:\n      - {run: x}\n",
		"zero agreements":      "version: 1\ngates:\n  check:\n    cache: {agreements: 0}\n    steps:\n      - {id: a, run: x}\n",
		"a ui that is not one": "version: 1\nui: fancy\ngates:\n  check:\n    steps:\n      - {id: a, run: x}\n",
		"isolate elsewhere":    "version: 1\ngates:\n  check:\n    steps:\n      - {id: a, run: x, isolate: docker}\n",
	} {
		if _, err := yamlfile.Parse(yamlfile.Name, []byte(doc)); err == nil {
			t.Fatalf("%s: the loader takes it, so this case proves nothing", name)
		}
		if problems := schematest.Validate(schema, schematest.FromYAML(t, []byte(doc)), false); len(problems) == 0 {
			t.Errorf("%s: the schema takes what the loader refuses", name)
		}
	}
	if !slices.Contains(schematest.Locations(schema)[0].Keys, "gates") {
		t.Fatal("the root object lists gates")
	}
}
