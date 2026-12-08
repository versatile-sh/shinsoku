package yamlfile_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/config/yamlfile"
	"github.com/versatile-sh/shinsoku/port"
)

const cacheExample = `version: 1
gates:
  check:
    cache: {agreements: 20, store: fs, ignore-env: ["CI_*"]}
    tools: ["node --version"]
    steps:
      - id: gen
        run: go generate ./...
        inputs: ["**/*.go"]
        outputs: []
      - id: build
        run: make
        inputs: ["src/**"]
        outputs: ["bin/**"]
      - id: lint
        run: lint
        inputs: ["src/**"]
`

func TestParseReadsCacheToolsAndOutputsAndRoundTrips(t *testing.T) {
	cfg, err := yamlfile.Parse("shinsoku.yml", []byte(cacheExample))
	if err != nil {
		t.Fatal(err)
	}
	g := cfg.Gates[0]
	if g.Cache == nil || !reflect.DeepEqual(*g.Cache, port.CacheConfig{Agreements: 20, Store: "fs", IgnoreEnv: []string{"CI_*"}}) {
		t.Fatalf("cache %+v", g.Cache)
	}
	if !slices.Equal(g.Tools, []string{"node --version"}) {
		t.Fatalf("tools %v", g.Tools)
	}
	gen, build, lint := g.Steps[0], g.Steps[1], g.Steps[2]
	if !gen.OutputsSet || len(gen.Outputs) != 0 || !build.OutputsSet || !slices.Equal(build.Outputs, []string{"bin/**"}) || lint.OutputsSet {
		t.Fatalf("outputs %+v %+v %+v", gen, build, lint)
	}
	data, err := yamlfile.Encode(cfg)
	if err != nil {
		t.Fatal(err)
	}
	back, err := yamlfile.Parse("shinsoku.yml", data)
	if err != nil || !reflect.DeepEqual(back, cfg) {
		t.Fatalf("round trip: %v\n%s", err, data)
	}
}

func TestParseRejectsABadCache(t *testing.T) {
	for _, c := range []struct{ yml, want string }{
		{strings.Replace(cacheExample, "agreements: 20", "agreements: 0", 1), "agreements"},
		{strings.Replace(cacheExample, "store: fs", "stor: fs", 1), "stor"},
	} {
		_, err := yamlfile.Parse("shinsoku.yml", []byte(c.yml))
		if !errors.Is(err, port.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v", c.want, err)
		}
	}
	if _, err := yamlfile.Parse("shinsoku.yml", []byte(strings.Replace(cacheExample, `outputs: ["bin/**"]`, `outputs: bin`, 1))); err == nil || !strings.Contains(err.Error(), "line 14") {
		t.Fatalf("outputs that are not a list: %v", err)
	}
}
