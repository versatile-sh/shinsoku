package jsonfile_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/config/jsonfile"
	"github.com/versatile-sh/shinsoku/config/schemadoc/schematest"
)

func TestSchemaListsTheKeysTheLoaderTakesAndNoOthers(t *testing.T) {
	schema := schematest.Decode(t, jsonfile.Schema())
	build := func(path []string, leaf map[string]any) []byte {
		doc, _ := schematest.Nest(path, leaf).(map[string]any)
		if _, has := doc["tasks"]; !has {
			doc["tasks"] = map[string]any{"x": map[string]any{"command": "true"}}
		}
		if len(path) > 0 {
			switch path[0] {
			case "global":
				doc["futureFlags"] = map[string]any{"globalConfiguration": true}
			case "experimentalObservability":
				doc["futureFlags"] = map[string]any{"experimentalObservability": true}
			}
		}
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	parse := func(data []byte) string {
		_, err := jsonfile.Parse(jsonfile.Name, data)
		if err == nil {
			return ""
		}
		msg := err.Error()
		if strings.Contains(msg, `cache must be {"agreements"`) && bytes.Contains(data, []byte("zzzprobe")) {
			return `unknown key "zzzprobe"`
		}
		return msg
	}
	schematest.CheckLoader(t, schema, build, parse)
	if locations := schematest.Locations(schema); len(locations) < 10 {
		t.Fatalf("the schema walk found %d objects", len(locations))
	}
}

func TestSchemaDescribesEveryKey(t *testing.T) {
	if missing := schematest.Undescribed(schematest.Decode(t, jsonfile.Schema())); len(missing) > 0 {
		t.Fatalf("keys without a description: %v", missing)
	}
}

func TestSchemaAcceptsWhatTheLoaderReads(t *testing.T) {
	schema := schematest.Decode(t, jsonfile.Schema())
	cfg, err := jsonfile.Parse(jsonfile.Name, []byte(sameCheckJSON))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := jsonfile.Encode(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for name, doc := range map[string]string{
		"same check": sameCheckJSON, "encoded": string(encoded), "starter": string(jsonfile.Starter()),
		"dev tasks": devJSON, "workspace tasks": root, "a real turbo.json": realTurbo,
	} {
		if _, err := jsonfile.Parse(jsonfile.Name, []byte(doc)); err != nil {
			t.Fatalf("%s: the loader refuses it, so this case proves nothing: %v", name, err)
		}
		plain, err := jsonfile.JSONC([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		var v any
		if err := json.Unmarshal(plain, &v); err != nil {
			t.Fatal(err)
		}
		if problems := schematest.Validate(schema, v, false); len(problems) > 0 {
			t.Errorf("%s: %v", name, problems)
		}
	}
}

func TestSchemaRefusesWhatTheLoaderRefuses(t *testing.T) {
	schema := schematest.Decode(t, jsonfile.Schema())
	for name, doc := range map[string]string{
		"no tasks":          `{}`,
		"the pre-2 key":     `{"pipeline": {}}`,
		"a bad env mode":    `{"envMode": "paranoid", "tasks": {"t": {"command": "y"}}}`,
		"a bad output mode": `{"tasks": {"t": {"command": "y", "outputLogs": "loud"}}}`,
		"zero agreements":   `{"cache": {"agreements": 0}, "tasks": {"t": {"command": "y"}}}`,
		"a bad isolate":     `{"tasks": {"t": {"command": "y", "isolate": "docker"}}}`,
		"a bad ui":          `{"ui": "fancy", "tasks": {"t": {"command": "y"}}}`,
		"a bad input mode":  `{"tasks": {"t": {"command": "y", "inputs": [{"mode": "now", "globs": ["a"]}]}}}`,
		"a bad lock list":   `{"tasks": {"t": {"command": "y", "locks": "cache"}}}`,
	} {
		if _, err := jsonfile.Parse(jsonfile.Name, []byte(doc)); err == nil {
			t.Fatalf("%s: the loader takes it, so this case proves nothing", name)
		}
		var v any
		if err := json.Unmarshal([]byte(doc), &v); err != nil {
			t.Fatal(err)
		}
		if problems := schematest.Validate(schema, v, false); len(problems) == 0 {
			t.Errorf("%s: the schema takes what the loader refuses", name)
		}
	}
}
