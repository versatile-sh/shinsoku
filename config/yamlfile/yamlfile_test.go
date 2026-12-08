package yamlfile_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/config/yamlfile"
	"github.com/versatile-sh/shinsoku/port"
)

const example = `version: 1
gates:
  check:
    steps:
      - id: tools
        run: go build -o .bin/ ./cmd/...
      - id: lint
        run: mise run lint
        needs: [tools]
        locks: [gocache]
        env: { FOO: bar }
        dir: sub/dir/
        timeout: 30m
      - id: test
        run: ["cmd one", "cmd two"]
  fast:
    steps:
      - id: vet
        run: go vet ./...
`

func TestParseReadsTheContract(t *testing.T) {
	cfg, err := yamlfile.Parse("shinsoku.yml", []byte(example))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Gates) != 2 || cfg.Gates[0].Name != "check" || cfg.Gates[1].Name != "fast" {
		t.Fatalf("gates %+v", cfg.Gates)
	}
	lint := cfg.Gates[0].Steps[1]
	if lint.Dir != "sub/dir" || lint.Timeout != 30*time.Minute || lint.Env["FOO"] != "bar" || !slices.Equal(lint.Needs, []string{"tools"}) || !slices.Equal(lint.Locks, []string{"gocache"}) {
		t.Fatalf("lint %+v", lint)
	}
	if got := cfg.Gates[0].Steps[2].Run; !slices.Equal(got, []string{"cmd one", "cmd two"}) {
		t.Fatalf("test run %v", got)
	}
	if got := cfg.Gates[0].Steps[0].Run; !slices.Equal(got, []string{"go build -o .bin/ ./cmd/..."}) {
		t.Fatalf("tools run %v", got)
	}
}

func TestParseRejectsWithFileStepAndFix(t *testing.T) {
	tests := []struct {
		name string
		yml  string
		want []string
	}{
		{"unknown step key", "version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: x\n        need: [b]\n", []string{"shinsoku.yml:", "line 7", `unknown key "need"`, "fix:", "needs"}},
		{"unknown top key", "version: 1\ngate: {}\n", []string{"shinsoku.yml:", `unknown key "gate"`}},
		{"wrong version", "version: 2\ngates: {}\n", []string{"version is 2", "fix: set version: 1"}},
		{"no gates", "version: 1\n", []string{"no gates"}},
		{"bad timeout", "version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: x\n        timeout: soon\n", []string{"timeout \"soon\""}},
		{"unknown need", "version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: x\n        needs: [b]\n", []string{"shinsoku.yml:", `gate "check", step "a"`, `needs "b"`, "fix:"}},
		{"duplicate", "version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: x\n      - id: a\n        run: y\n", []string{`step "a" is defined twice`}},
		{"cycle", "version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: x\n        needs: [b]\n      - id: b\n        run: y\n        needs: [a]\n", []string{"cycle"}},
		{"run map", "version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: {x: 1}\n", []string{"run must be a command or a list"}},
		{"reserved hash", "version: 1\ngates:\n  check:\n    steps:\n      - id: a#01\n        run: x\n", []string{`step "a#01"`, "has a '#' in its id"}},
		{"bad isolate", "version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: x\n        isolate: container\n", []string{`isolate "container"`, "fix: use isolate: worktree"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := yamlfile.Parse("shinsoku.yml", []byte(tt.yml))
			if err == nil {
				t.Fatal("accepted")
			}
			if !errors.Is(err, port.ErrInvalid) {
				t.Errorf("%v is not ErrInvalid", err)
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
		})
	}
}

func TestEncodeRoundTrips(t *testing.T) {
	cfg, err := yamlfile.Parse("shinsoku.yml", []byte(example))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Gates[0].Steps[1].Env["MODE"] = "off"
	data, err := yamlfile.Encode(cfg)
	if err != nil {
		t.Fatal(err)
	}
	back, err := yamlfile.Parse("shinsoku.yml", data)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	if len(back.Gates) != len(cfg.Gates) {
		t.Fatalf("gates %d", len(back.Gates))
	}
	for gi, g := range cfg.Gates {
		for si, s := range g.Steps {
			b := back.Gates[gi].Steps[si]
			if b.ID != s.ID || !slices.Equal(b.Run, s.Run) || !slices.Equal(b.Needs, s.Needs) || !slices.Equal(b.Locks, s.Locks) || b.Dir != s.Dir || b.Timeout != s.Timeout || len(b.Env) != len(s.Env) {
				t.Errorf("step %s: %+v, want %+v", s.ID, b, s)
			}
		}
	}
	if !strings.Contains(string(data), `MODE: "off"`) {
		t.Errorf("env value not quoted:\n%s", data)
	}
}

const goExample = `version: 1
gates:
  check:
    steps:
      - id: test
        run: go test -race -count=1 -timeout 75m ./...
        isolate: worktree
        go:
          packages: ["./..."]
          flags: "-race -count=1 -timeout 75m"
      - id: empty
        run: "true"
        go: {}
`

func TestParseReadsGoAndIsolate(t *testing.T) {
	cfg, err := yamlfile.Parse("shinsoku.yml", []byte(goExample))
	if err != nil {
		t.Fatal(err)
	}
	s := cfg.Gates[0].Steps[0]
	want := &port.GoTask{Packages: []string{"./..."}, Flags: "-race -count=1 -timeout 75m"}
	if s.Isolate != port.IsolateWorktree || !reflect.DeepEqual(s.Go, want) {
		t.Fatalf("step %+v go %+v", s, s.Go)
	}
	if cfg.Gates[0].Steps[1].Go == nil || len(cfg.Gates[0].Steps[1].Go.Packages) != 0 || cfg.Gates[0].Steps[1].Go.Flags != "" {
		t.Fatalf("empty go: %+v", cfg.Gates[0].Steps[1].Go)
	}
	data, err := yamlfile.Encode(cfg)
	if err != nil {
		t.Fatal(err)
	}
	back, err := yamlfile.Parse("shinsoku.yml", data)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	if !reflect.DeepEqual(back, cfg) {
		t.Fatalf("round trip:\n%+v\n%+v\n%s", back.Gates[0].Steps[0], s, data)
	}
}

func TestStarterIsValid(t *testing.T) {
	if _, err := yamlfile.Parse("shinsoku.yml", yamlfile.Starter()); err != nil {
		t.Fatal(err)
	}
}

func TestUnknownGoKeyIsRejected(t *testing.T) {
	_, err := yamlfile.Parse("shinsoku.yml", []byte("version: 1\ngates:\n  check:\n    steps:\n      - id: t\n        run: go test ./...\n        go: {packages: [./...], shards: 2}\n"))
	if !errors.Is(err, port.ErrInvalid) || !strings.Contains(err.Error(), `unknown key "shards"`) {
		t.Fatalf("err %v", err)
	}
}

func TestGateEnvIsUnderEachStepEnv(t *testing.T) {
	cfg, err := yamlfile.Parse("shinsoku.yml", []byte("version: 1\ngates:\n  check:\n    env: {A: gate, B: gate}\n    steps:\n      - id: t\n        run: \"true\"\n        env: {B: step}\n      - id: u\n        run: \"true\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if s := cfg.Gates[0].Steps; s[0].Env["A"] != "gate" || s[0].Env["B"] != "step" || s[1].Env["B"] != "gate" {
		t.Fatalf("env %v %v", s[0].Env, s[1].Env)
	}
}
