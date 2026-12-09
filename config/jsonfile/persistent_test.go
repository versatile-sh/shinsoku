package jsonfile_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/config/jsonfile"
	"github.com/versatile-sh/shinsoku/config/yamlfile"
)

const devJSON = `{"tasks": {
  "db": {"command": "serve-db", "persistent": true},
  "web": {"command": "serve-web", "persistent": true, "interactive": true, "interruptible": true, "with": ["db"]},
  "test": {"command": "go test ./..."}
}}`

const devYML = `version: 1
gates:
  check:
    steps:
      - id: db
        run: serve-db
        persistent: true
      - id: web
        run: serve-web
        persistent: true
        interactive: true
        interruptible: true
        with: [db]
      - id: test
        run: go test ./...
`

func TestPersistentKeysParseTheSameInBothFormatsAndRoundTrip(t *testing.T) {
	fromJSON, err := jsonfile.Parse(jsonfile.Name, []byte(devJSON))
	if err != nil {
		t.Fatal(err)
	}
	fromYML, err := yamlfile.Parse(yamlfile.Name, []byte(devYML))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fromJSON, fromYML) {
		t.Fatalf("json\n%+v\nyml\n%+v", fromJSON, fromYML)
	}
	steps := fromJSON.Gates[0].Steps
	if db := steps[0]; !db.Persistent || db.Interactive {
		t.Errorf("db %+v", db)
	}
	if web := steps[1]; !web.Persistent || !web.Interactive || !web.Interruptible || !reflect.DeepEqual(web.With, []string{"db"}) {
		t.Errorf("interactive is its own key: %+v", web)
	}
	if steps[2].Persistent || steps[2].Interactive {
		t.Errorf("test %+v", steps[2])
	}
	data, err := jsonfile.Encode(fromJSON)
	if err != nil {
		t.Fatal(err)
	}
	again, err := jsonfile.Parse(jsonfile.Name, data)
	if err != nil || !reflect.DeepEqual(fromJSON, again) {
		t.Fatalf("json round trip: %v\n%s", err, data)
	}
	yml, err := yamlfile.Encode(fromJSON)
	if err != nil {
		t.Fatal(err)
	}
	viaYML, err := yamlfile.Parse(yamlfile.Name, yml)
	if err != nil || !reflect.DeepEqual(fromJSON, viaYML) {
		t.Fatalf("yml round trip: %v\n%s", err, yml)
	}
}

func TestPersistentRulesFailAtLoad(t *testing.T) {
	cases := map[string]struct{ json, want string }{
		"a need on a persistent task": {`{"tasks": {"dev": {"command": "x", "persistent": true}, "e2e": {"command": "y", "dependsOn": ["dev"]}}}`, "persistent task"},
		"interactive alone":           {`{"tasks": {"dev": {"command": "x", "interactive": true}}}`, "not persistent"},
		"interruptible alone":         {`{"tasks": {"dev": {"command": "x", "interruptible": true}}}`, "not persistent"},
		"a with that is unknown":      {`{"tasks": {"dev": {"command": "x", "persistent": true, "with": ["ghost"]}}}`, `with "ghost"`},
		"persistent not a bool":       {`{"tasks": {"dev": {"command": "x", "persistent": "yes"}}}`, "persistent must be true or false"},
	}
	for name, c := range cases {
		if _, err := jsonfile.Parse(jsonfile.Name, []byte(c.json)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want %q", name, err, c.want)
		}
	}
}
