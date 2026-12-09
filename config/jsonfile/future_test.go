package jsonfile_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/config/jsonfile"
	"github.com/versatile-sh/shinsoku/port"
)

func TestGlobalConfigurationMovesTheRootKeysUnderGlobal(t *testing.T) {
	file := `{"futureFlags": {"globalConfiguration": true},
	  "global": {"inputs": ["tsconfig.json"], "env": ["CI_X"], "passThroughEnv": ["HOME_X"], "ui": "stream"},
	  "tasks": {"b": {"env": ["B_X"]}}}`
	cfg, err := jsonfile.Parse("turbo.json", []byte(file))
	if err != nil {
		t.Fatal(err)
	}
	g := cfg.Gates[0]
	if !slices.Equal(g.Inputs, []string{"tsconfig.json"}) || len(g.Always) != 0 {
		t.Errorf("global inputs %q always %q: inputs go to each task, not to the global hash", g.Inputs, g.Always)
	}
	if s := g.Steps[0]; !slices.Contains(s.Declared, "CI_X") || !slices.Contains(s.Declared, "B_X") || !slices.Contains(s.PassThrough, "HOME_X") {
		t.Errorf("env %q pass %q", s.Declared, s.PassThrough)
	}
	if cfg.UI != "stream" || !g.Future.GlobalConfiguration {
		t.Errorf("ui %q future %+v", cfg.UI, g.Future)
	}
}

func TestGlobalConfigurationRefusesTheOtherShape(t *testing.T) {
	cases := map[string]struct{ file, want string }{
		"root key with the flag": {`{"futureFlags": {"globalConfiguration": true}, "globalEnv": ["A"], "tasks": {"b": {}}}`, "move it to global.env"},
		"root inputs":            {`{"futureFlags": {"globalConfiguration": true}, "globalDependencies": ["a"], "tasks": {"b": {}}}`, "move it to global.inputs"},
		"global without flag":    {`{"global": {"ui": "tui"}, "tasks": {"b": {}}}`, "global needs futureFlags.globalConfiguration"},
		"unknown global key":     {`{"futureFlags": {"globalConfiguration": true}, "global": {"tasks": {}}, "tasks": {"b": {}}}`, "global takes inputs"},
	}
	for name, c := range cases {
		if _, err := jsonfile.Parse("turbo.json", []byte(c.file)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

func TestExperimentalObservabilityReadsTheOtelKeys(t *testing.T) {
	file := `{"futureFlags": {"experimentalObservability": true},
	  "experimentalObservability": {"otel": {"enabled": true, "protocol": "http/protobuf", "endpoint": "https://c.example.com:4318",
	    "headers": {"k": "v"}, "timeoutMs": 2500, "intervalMs": 100, "resource": {"service.namespace": "ci"}, "useRemoteCacheToken": true,
	    "metrics": {"runSummary": false, "taskDetails": true, "runAttributes": {"id": true, "scmRevision": true}, "taskAttributes": {"id": true, "hashes": true}}}},
	  "tasks": {"b": {}}}`
	cfg, err := jsonfile.Parse("turbo.json", []byte(file))
	if err != nil {
		t.Fatal(err)
	}
	o := cfg.Otel
	if o == nil || o.Enabled == nil || !*o.Enabled || o.Protocol != "http/protobuf" || o.Endpoint != "https://c.example.com:4318" || o.Headers["k"] != "v" {
		t.Fatalf("otel %+v", o)
	}
	if o.Timeout != 2500*time.Millisecond || o.Interval != 100*time.Millisecond || o.Resource["service.namespace"] != "ci" || !o.UseRemoteCacheToken {
		t.Fatalf("otel %+v", o)
	}
	if o.RunSummary == nil || *o.RunSummary || o.TaskDetails == nil || !*o.TaskDetails || !o.RunID || !o.ScmRevision || !o.TaskID || !o.TaskHashes {
		t.Fatalf("metrics %+v", o)
	}
	for name, c := range map[string]struct{ file, want string }{
		"no flag":   {`{"experimentalObservability": {"otel": {}}, "tasks": {"b": {}}}`, "needs futureFlags.experimentalObservability"},
		"plain URL": {`{"futureFlags": {"experimentalObservability": true}, "experimentalObservability": {"otel": {"endpoint": "http://c"}}, "tasks": {"b": {}}}`, "is not an https URL"},
		"bad key":   {`{"futureFlags": {"experimentalObservability": true}, "experimentalObservability": {"otel": {"port": 1}}, "tasks": {"b": {}}}`, "otel takes enabled"},
	} {
		if _, err := jsonfile.Parse("turbo.json", []byte(c.file)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

func TestTaskDescriptionIsKept(t *testing.T) {
	cfg, err := jsonfile.Parse("shinsoku.json", []byte(`{"tasks": {"b": {"command": "true", "description": "build the thing"}}}`))
	if err != nil || cfg.Gates[0].Steps[0].Description != "build the thing" {
		t.Fatalf("%v %+v", err, cfg)
	}
}

func TestEncodeKeepsTheFutureFlagsAndTheObservability(t *testing.T) {
	file := `{"futureFlags": {"globalConfiguration": true, "experimentalObservability": true, "hashFilePermissions": true},
	  "global": {"inputs": ["tsconfig.json"], "ui": "stream", "concurrency": "4",
	    "experimentalObservability": {"otel": {"enabled": true, "protocol": "grpc", "endpoint": "https://c.example.com:4317",
	      "headers": {"k": "v"}, "timeoutMs": 2500, "intervalMs": 100, "resource": {"service.namespace": "ci"}, "useRemoteCacheToken": true,
	      "metrics": {"runSummary": false, "taskDetails": true, "runAttributes": {"scmRevision": true}, "taskAttributes": {"id": true}}}}},
	  "tasks": {"b": {"command": "go build ./..."}}}`
	cfg, err := jsonfile.Parse(jsonfile.Name, []byte(file))
	if err != nil {
		t.Fatal(err)
	}
	data, err := jsonfile.Encode(cfg)
	if err != nil {
		t.Fatal(err)
	}
	again, err := jsonfile.Parse(jsonfile.Name, data)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	if !reflect.DeepEqual(cfg, again) {
		t.Fatalf("round trip changed the config:\n%s", data)
	}
	if again.Otel == nil || again.Otel.Endpoint != "https://c.example.com:4317" || !again.Gates[0].Future.HashFilePermissions {
		t.Fatalf("encoded:\n%s", data)
	}
}

func TestEncodeRefusesGlobalDependenciesWithGlobalConfiguration(t *testing.T) {
	g := port.Gate{Always: []string{"a"}, Future: port.FutureFlags{GlobalConfiguration: true}, Steps: []port.Step{{ID: "b", Run: []string{"true"}}}}
	if _, err := jsonfile.Encode(port.Config{Gates: []port.Gate{g}}); !errors.Is(err, port.ErrInvalid) {
		t.Fatalf("err %v, want ErrInvalid", err)
	}
}

func TestEncodeRefusesOtelWithoutTheObservabilityFlag(t *testing.T) {
	g := port.Gate{Steps: []port.Step{{ID: "b", Run: []string{"true"}}}}
	if _, err := jsonfile.Encode(port.Config{Gates: []port.Gate{g}, Otel: &port.Otel{Endpoint: "https://c.example.com"}}); !errors.Is(err, port.ErrInvalid) {
		t.Fatalf("err %v, want ErrInvalid", err)
	}
	g.Future.ExperimentalObservability = true
	if _, err := jsonfile.Encode(port.Config{Gates: []port.Gate{g}, Otel: &port.Otel{Endpoint: "https://c.example.com"}}); err != nil {
		t.Fatalf("with the flag: %v", err)
	}
}
