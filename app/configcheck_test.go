package app_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

type checkProblem struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Key     string `json:"key"`
	Message string `json:"message"`
	Fix     string `json:"fix"`
}

type checkResult struct {
	Schema   int            `json:"schema"`
	File     string         `json:"file"`
	OK       bool           `json:"ok"`
	Gates    int            `json:"gates"`
	Tasks    int            `json:"tasks"`
	Problems []checkProblem `json:"problems"`
	Notices  []string       `json:"notices"`
}

func checkJSON(t *testing.T, env app.Env) (checkResult, result) {
	t.Helper()
	r := cli(t, env, "config", "check", "--json")
	var out checkResult
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("config check --json: %v\n%s%s", err, r.stdout, r.stderr)
	}
	return out, r
}

const twoUnknownKeys = `version: 1
gates:
  check:
    steps:
      - id: a
        run: x
        nope: 1
      - id: b
        run: y
        later: 2
`

func TestConfigCheckNamesEachProblemWithItsLineKeyAndFix(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "shinsoku.yml", twoUnknownKeys)
	env := newEnv(t, dir)
	text := cli(t, env, "config", "check")
	if text.code != app.ExitUsage || text.stderr != "" {
		t.Fatalf("%d\n%s%s", text.code, text.stdout, text.stderr)
	}
	for _, want := range []string{"shinsoku.yml: 2 problems", `shinsoku.yml:7: unknown key "nope" in a step`, `shinsoku.yml:10: unknown key "later" in a step`, "fix: a step takes id, run, needs"} {
		if !strings.Contains(text.stdout, want) {
			t.Errorf("no %q in\n%s", want, text.stdout)
		}
	}
	out, r := checkJSON(t, env)
	if r.code != app.ExitUsage || r.stderr != "" || out.Schema != 1 || out.OK || out.File != "shinsoku.yml" || len(out.Problems) != 2 {
		t.Fatalf("%d %+v\n%s", r.code, out, r.stderr)
	}
	first, second := out.Problems[0], out.Problems[1]
	if first.File != "shinsoku.yml" || first.Line != 7 || first.Key != "nope" || !strings.HasPrefix(first.Fix, "a step takes") || second.Line != 10 || second.Key != "later" {
		t.Fatalf("%+v %+v", first, second)
	}
}

func TestConfigCheckRunsTheWholeLoad(t *testing.T) {
	cases := map[string]struct{ file, body, message, fix string }{
		"a duplicate id":                 {"shinsoku.yml", "version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: x\n      - id: a\n        run: y\n", "is defined twice", "give every step a unique id"},
		"an unknown need":                {"shinsoku.yml", "version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: x\n        needs: [zz]\n", `needs "zz", which is not a step of this gate`, "use one of: a"},
		"a cycle":                        {"shinsoku.yml", "version: 1\ngates:\n  check:\n    steps:\n      - {id: a, run: x, needs: [b]}\n      - {id: b, run: y, needs: [a]}\n", "is part of a needs cycle", "remove one of these needs"},
		"no gates":                       {"shinsoku.yml", "version: 1\n", "no gates", "add a gate under gates:"},
		"zero agreements":                {"shinsoku.yml", "version: 1\ngates:\n  check:\n    cache: {agreements: 0}\n    steps:\n      - {id: a, run: x}\n", "has cache agreements 0", "at least 1"},
		"a task of its own need":         {"shinsoku.json", `{"tasks": {"a": {"command": "x", "dependsOn": ["a"]}}}`, "needs itself", "remove it from its own needs"},
		"a cache folder without a cache": {"shinsoku.json", `{"cacheDir": "d", "tasks": {"a": {"command": "x"}}}`, "cacheDir is set and caching is off", `"agreements"`},
		"a remote cache that is no URL":  {"shinsoku.json", `{"remoteCache": {"apiUrl": "ftp://x"}, "tasks": {"a": {"command": "x"}}}`, `remoteCache apiUrl "ftp://x" is not an http or https URL`, ""},
		"an unknown key of a task":       {"shinsoku.json", "{\n  \"tasks\": {\n    \"a\": {\n      \"command\": \"x\",\n      \"nope\": 1\n    }\n  }\n}\n", `unknown key "nope" in task "a"`, "a task takes command"},
		"a key twice":                    {"shinsoku.json", "{\n  \"tasks\": {\"a\": {\"command\": \"x\"}},\n  \"ui\": \"tui\",\n  \"ui\": \"stream\"\n}\n", `"ui" twice`, "keep one"},
	}
	for name, c := range cases {
		dir := t.TempDir()
		writeFile(t, dir, c.file, c.body)
		out, r := checkJSON(t, newEnv(t, dir))
		if r.code != app.ExitUsage || out.OK || out.File != c.file || len(out.Problems) == 0 {
			t.Errorf("%s: %d %+v", name, r.code, out)
			continue
		}
		p := out.Problems[0]
		if !strings.Contains(p.Message, c.message) || !strings.Contains(p.Fix, c.fix) {
			t.Errorf("%s: message %q fix %q, want %q and %q", name, p.Message, p.Fix, c.message, c.fix)
		}
	}
}

func TestConfigCheckFindsTheLineOfAKeyTheLoaderDoesNotNumber(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "shinsoku.json", "{\n  \"tasks\": {\n    \"a\": {\n      \"command\": \"x\",\n      \"nope\": 1\n    }\n  }\n}\n")
	out, _ := checkJSON(t, newEnv(t, dir))
	if len(out.Problems) != 1 || out.Problems[0].Key != "nope" || out.Problems[0].Line != 5 {
		t.Fatalf("%+v", out.Problems)
	}
}

func TestConfigCheckPassesAValidFileAndKeepsItsNotices(t *testing.T) {
	dir := setup(t)
	env := newEnv(t, dir)
	r := cli(t, env, "config", "check")
	if r.code != app.ExitOK || r.stdout != "shinsoku.yml: ok, 1 gate, 4 tasks\n" || r.stderr != "" {
		t.Fatalf("%d %q %q", r.code, r.stdout, r.stderr)
	}
	out, _ := checkJSON(t, env)
	if !out.OK || out.Gates != 1 || out.Tasks != 4 || out.Problems == nil || len(out.Problems) != 0 || out.Notices == nil {
		t.Fatalf("%+v", out)
	}
	noisy := t.TempDir()
	writeFile(t, noisy, "shinsoku.json", `{"tags": ["a"], "tasks": {"a": {"command": "x"}}}`)
	out, r = checkJSON(t, newEnv(t, noisy))
	if r.code != app.ExitOK || !out.OK || len(out.Notices) != 1 || !strings.Contains(out.Notices[0], "key tags is ignored") {
		t.Fatalf("%d %+v", r.code, out)
	}
}

func TestConfigCheckSaysWhenThereIsNoFileOrTwo(t *testing.T) {
	empty := t.TempDir()
	out, r := checkJSON(t, newEnv(t, empty))
	if r.code != app.ExitUsage || out.File != "" || len(out.Problems) != 1 || !strings.Contains(out.Problems[0].Message, "no shinsoku.yml or shinsoku.json in") || out.Problems[0].Fix != "shinsoku init" {
		t.Fatalf("%d %+v", r.code, out)
	}
	both := setup(t)
	writeFile(t, both, "shinsoku.json", `{"tasks": {"a": {"command": "x"}}}`)
	out, r = checkJSON(t, newEnv(t, both))
	if r.code != app.ExitUsage || len(out.Problems) != 1 || !strings.Contains(out.Problems[0].Message, "both shinsoku.yml and shinsoku.json are in") {
		t.Fatalf("%d %+v", r.code, out)
	}
}

func TestConfigTakesOnlyCheck(t *testing.T) {
	env := newEnv(t, t.TempDir())
	for _, args := range [][]string{{"config"}, {"config", "show"}, {"config", "check", "extra"}} {
		if r := cli(t, env, args...); r.code != app.ExitUsage || !strings.Contains(r.stderr, "config takes check") {
			t.Errorf("%v: %d %s", args, r.code, r.stderr)
		}
	}
	if r := cli(t, env, "config", "--help"); r.code != app.ExitOK || !strings.Contains(r.stdout, "usage: shinsoku config check") {
		t.Errorf("%d %s%s", r.code, r.stdout, r.stderr)
	}
}
