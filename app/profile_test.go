package app_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

type traceFile struct {
	TraceEvents []struct {
		Name string         `json:"name"`
		Ph   string         `json:"ph"`
		TS   *int64         `json:"ts"`
		Dur  int64          `json:"dur"`
		PID  int            `json:"pid"`
		TID  int            `json:"tid"`
		Args map[string]any `json:"args"`
	} `json:"traceEvents"`
}

func readTrace(t *testing.T, path string) traceFile {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var tr traceFile
	if err := json.Unmarshal(data, &tr); err != nil {
		t.Fatalf("the trace is not JSON: %v\n%s", err, data)
	}
	return tr
}

func TestProfileWritesATraceWithAnEventPerTaskAndPhase(t *testing.T) {
	p := envProjectWith(t)
	r := cli(t, p.env, "run", "--profile=prof")
	if r.code != app.ExitOK || !strings.Contains(r.stderr, "prof.json") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	tr := readTrace(t, filepath.Join(p.dir, ".shinsoku", "profiles", "prof.json"))
	seen := map[string]bool{}
	for _, e := range tr.TraceEvents {
		if e.Ph == "X" {
			if e.TS == nil || e.Dur < 1 || e.PID != 1 || e.TID < 1 || e.Args["task"] != "t" {
				t.Fatalf("event %+v lacks the trace fields", e)
			}
			seen[e.Name] = true
		}
	}
	for _, phase := range []string{"hash", "execute", "cache write"} {
		if !seen[phase] {
			t.Errorf("no %q event in %+v", phase, tr.TraceEvents)
		}
	}
	md, err := os.ReadFile(filepath.Join(p.dir, ".shinsoku", "profiles", "prof.md"))
	if err != nil || !strings.Contains(string(md), "| t | passed |") {
		t.Fatalf("summary %v:\n%s", err, md)
	}
}

func TestAnonProfileHoldsNoTaskNameOrPath(t *testing.T) {
	p := envProjectWith(t)
	if r := cli(t, p.env, "run", "--anon-profile=anon"); r.code != app.ExitOK {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	for _, name := range []string{"anon.json", "anon.md"} {
		data, err := os.ReadFile(filepath.Join(p.dir, ".shinsoku", "profiles", name))
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if strings.Contains(text, `"t"`) || strings.Contains(text, "| t |") || strings.Contains(text, p.dir) || strings.Contains(text, "seen.txt") || !strings.Contains(text, "task-1") {
			t.Errorf("%s is not anonymous:\n%s", name, text)
		}
	}
}

func TestProfileAndAnonProfileTogetherAreAUsageError(t *testing.T) {
	if r := cli(t, envProjectWith(t).env, "run", "--profile", "--anon-profile"); r.code != app.ExitUsage {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}

func TestADefaultProfileLeavesTheTreeClean(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"shinsoku.yml": "version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: \"true\"\n"})
	git(t, dir, "init", "-q")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	if r := cli(t, newEnv(t, dir), "run", "--profile"); r.code != app.ExitOK || !strings.Contains(r.stderr, filepath.Join(".shinsoku", "profiles", "profile-")) {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	next := runReport(t, cli(t, newEnv(t, dir), "run", "--json"))
	if next.Git == nil || next.Git.Dirty {
		t.Fatalf("git %+v: a default profile must not dirty the tree", next.Git)
	}
}

func TestADefaultProfileLeavesTheInputsAlone(t *testing.T) {
	p := newCacheProject(t, "", map[string]string{"src/a": "a", "shinsoku.json": `{"cache": {"agreements": 1}, "tasks": {"t": {"command": "true", "inputs": ["**"]}}}`})
	if err := os.Remove(filepath.Join(p.dir, "shinsoku.yml")); err != nil {
		t.Fatal(err)
	}
	before := planKeys(t, p.env)["t"].Key
	if r := cli(t, p.env, "run", "--profile"); r.code != app.ExitOK {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if after := planKeys(t, p.env)["t"].Key; before == "" || after != before {
		t.Fatalf("key %q became %q: a default profile must not enter the inputs", before, after)
	}
	if err := os.WriteFile(filepath.Join(p.dir, "extra.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if planKeys(t, p.env)["t"].Key == before {
		t.Fatal("a new root file left the key unchanged, so this test cannot see a profile written in the project")
	}
}

func TestANamedProfileStaysOutOfTheProjectTree(t *testing.T) {
	p := envProjectWith(t)
	if r := cli(t, p.env, "run", "--profile=src/prof"); r.code != app.ExitOK {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(p.dir, "src", "prof.json")); !os.IsNotExist(err) {
		t.Fatalf("a relative name landed in the hashed tree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(p.dir, ".shinsoku", "profiles", "src", "prof.json")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../out", "a/../../out"} {
		if r := cli(t, p.env, "run", "--profile="+name); r.code != app.ExitUsage || !strings.Contains(r.stderr, "leaves the profile folder") {
			t.Errorf("--profile=%s: %d %s", name, r.code, r.stderr)
		}
	}
}

func TestProfileWithDrySaysItWritesNothing(t *testing.T) {
	p := envProjectWith(t)
	r := cli(t, p.env, "run", "--profile", "--dry")
	if r.code != app.ExitOK || !strings.Contains(r.stderr, "--profile writes nothing") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(p.dir, ".shinsoku", "profiles")); !os.IsNotExist(err) {
		t.Fatalf("--dry wrote a profile: %v", err)
	}
}
