package app_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

const hashProject = `version: 1
gates:
  check:
    cache: {agreements: 1}
    steps:
      - id: h
        run: printf '%s %s' "$TURBO_HASH" "$TURBO_IS_TUI" > seen.txt
        inputs: ["src/**"]
`

func TestATaskSeesItsKeyAsTurboHashAndTheUIAsTurboIsTUI(t *testing.T) {
	p := newCacheProject(t, hashProject, map[string]string{"src/a": "a"})
	r, rep := p.run(t)
	if r.code != app.ExitOK {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	key := byID(rep)["h"].Cache.Key
	seen, err := os.ReadFile(filepath.Join(p.dir, "seen.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if key == "" || string(seen) != key+" false" {
		t.Fatalf("task saw %q, key %q", seen, key)
	}
}

func TestAnInheritedTurboHashOrARunOptionVariableNeverMovesAKey(t *testing.T) {
	p := newCacheProject(t, hashProject, map[string]string{"src/a": "a"})
	before := planKeys(t, p.env)["h"].Key
	for _, v := range []string{
		"TURBO_HASH=0123", "TURBO_IS_TUI=true", "TURBO_FORCE=false", "TURBO_CONCURRENCY=2", "TURBO_UI=false", "TURBO_RUN_SUMMARY=false",
		"TURBO_LOG_FILE=0", "TURBO_CACHE_MAX_AGE=7d", "TURBO_CACHE_MAX_SIZE=1gb", "TURBO_REMOTE_CACHE_TIMEOUT=5", "TURBO_PREFLIGHT=0",
		"TURBO_TEAMID=team_x", "TURBO_LOG_ORDER=grouped", "TURBO_PRINT_VERSION_DISABLED=1", "TURBO_NO_UPDATE_NOTIFIER=1",
	} {
		p.setEnviron(append(slices.Clone(os.Environ()), v))
		if after := planKeys(t, p.env)["h"].Key; before == "" || after != before {
			t.Fatalf("%s: key %q became %q", v, before, after)
		}
	}
	p.setEnviron(append(slices.Clone(os.Environ()), "OTHER_VALUE=1"))
	if other := planKeys(t, p.env)["h"].Key; other == before {
		t.Fatal("an ordinary variable did not move the key, so this test proves nothing")
	}
}

func TestARemoteCacheOrAffectedVariableNeverMovesAKey(t *testing.T) {
	p := newCacheProject(t, hashProject, map[string]string{"src/a": "a"})
	before := planKeys(t, p.env)["h"].Key
	for _, v := range []string{
		"TURBO_API=http://127.0.0.1:9", "SHINSOKU_API=http://127.0.0.1:9", "TURBO_TOKEN=rotated", "SHINSOKU_TOKEN=rotated",
		"TURBO_TEAM=team_y", "SHINSOKU_TEAM=team_y", "TURBO_REMOTE_CACHE_SIGNATURE_KEY=k2", "SHINSOKU_REMOTE_CACHE_SIGNATURE_KEY=k2",
		"TURBO_SCM_BASE=HEAD~1", "TURBO_SCM_HEAD=HEAD", "SHINSOKU_SCM_BASE=HEAD~1", "SHINSOKU_SCM_HEAD=HEAD",
	} {
		p.setEnviron(append(slices.Clone(os.Environ()), v))
		if after := planKeys(t, p.env)["h"].Key; before == "" || after != before {
			t.Fatalf("%s: key %q became %q", v, before, after)
		}
	}
	p.setEnviron(append(slices.Clone(os.Environ()), "OTHER_VALUE=1"))
	if other := planKeys(t, p.env)["h"].Key; other == before {
		t.Fatal("an ordinary variable did not move the key, so this test proves nothing")
	}
}

func TestNoCacheGivesNoTurboHash(t *testing.T) {
	p := newCacheProject(t, hashProject, map[string]string{"src/a": "a"})
	if r := cli(t, p.env, "run", "--no-cache"); r.code != app.ExitOK {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	if seen, err := os.ReadFile(filepath.Join(p.dir, "seen.txt")); err != nil || string(seen) != " false" {
		t.Fatalf("task saw %q (%v)", seen, err)
	}
}

func TestTheConcurrencyVariableWinsOverTheFileAndLosesToTheFlag(t *testing.T) {
	file := map[string]string{"shinsoku.json": `{"concurrency": "1", "tasks": {"a": {"command": "echo a"}, "b": {"command": "echo b"}}}`}
	env := flagsEnv(t, file)
	env.Environ = append(env.Environ, "TURBO_CONCURRENCY=2")
	if r := cli(t, env, "run"); r.code != app.ExitOK || !strings.Contains(r.stdout, ", 2 jobs") {
		t.Fatalf("variable: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if r := cli(t, env, "run", "--concurrency=3"); r.code != app.ExitOK || !strings.Contains(r.stdout, ", 3 jobs") {
		t.Fatalf("flag: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	env.Environ = append(env.Environ, "TURBO_CONCURRENCY=none")
	if r := cli(t, env, "run"); r.code != app.ExitUsage || !strings.Contains(r.stderr, `TURBO_CONCURRENCY="none"`) {
		t.Fatalf("bad variable: %d %s", r.code, r.stderr)
	}
}

func TestTheLogFileVariableWritesTheRecordsAlsoWhenTheRunFails(t *testing.T) {
	file := map[string]string{"shinsoku.json": `{"tasks": {"bad": {"command": "echo broke && exit 3"}}}`}
	env := flagsEnv(t, file)
	env.Environ = append(env.Environ, "TURBO_LOG_FILE=logs/run.json")
	if r := cli(t, env, "run"); r.code != app.ExitFail || !strings.Contains(r.stdout, "bad: broke") {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
	}
	data, err := os.ReadFile(filepath.Join(env.Dir, "logs", "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var recs []struct{ Source, Level, Text string }
	if err := json.Unmarshal(data, &recs); err != nil || !slices.ContainsFunc(recs, func(r struct{ Source, Level, Text string }) bool {
		return r.Source == "bad" && r.Level == "stdout" && r.Text == "broke"
	}) {
		t.Fatalf("records %+v (%v)\n%s", recs, err, data)
	}
	if err := os.Remove(filepath.Join(env.Dir, "logs", "run.json")); err != nil {
		t.Fatal(err)
	}
	if r := cli(t, env, "run", "--dry"); r.code != app.ExitOK {
		t.Fatalf("dry: %d %s", r.code, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(env.Dir, "logs", "run.json")); !os.IsNotExist(err) {
		t.Fatalf("--dry wrote the log file: %v", err)
	}
}

func TestTheLogFileVariableTrueSummarizes(t *testing.T) {
	env := flagsEnv(t, map[string]string{"shinsoku.yml": flagsProject})
	env.Environ = append(env.Environ, "TURBO_LOG_FILE=1")
	if r := cli(t, env, "run"); r.code != app.ExitOK || !strings.Contains(r.stdout, "summary  ") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestTheRootTurboJSONVariableReadsTheFileItNames(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"turbo.json":        `{"tasks": {"alpha": {"command": "echo a"}}}`,
		"config/turbo.json": `{"tasks": {"omega": {"command": "echo o"}}}`,
	})
	for _, file := range []string{"config/turbo.json", filepath.Join(dir, "config", "turbo.json")} {
		r := cli(t, newEnv(t, dir, "TURBO_ROOT_TURBO_JSON="+file), "ls")
		if r.code != app.ExitOK || !strings.Contains(r.stdout, "omega") || strings.Contains(r.stdout, "alpha") {
			t.Fatalf("%s: %d\n%s%s", file, r.code, r.stdout, r.stderr)
		}
	}
	if r := cli(t, newEnv(t, dir), "ls"); r.code != app.ExitOK || !strings.Contains(r.stdout, "alpha") {
		t.Fatalf("without the variable: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestTheCacheDirVariableIsWhereRunWritesAndCacheStatusReads(t *testing.T) {
	p := newCacheProject(t, passFail, map[string]string{"src/a.txt": "a"})
	p.setEnviron(append(slices.Clone(os.Environ()), "TURBO_CACHE_DIR=from-env"))
	if r, _ := p.run(t); r.code != app.ExitFail {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	if entries, err := os.ReadDir(filepath.Join(p.dir, "from-env")); err != nil || len(entries) == 0 {
		t.Fatalf("nothing under from-env: %v", err)
	}
	if _, n, _, _ := p.status(t, "ok"); n != 1 {
		t.Fatalf("cache status read %d entries of ok", n)
	}
}

func TestThePackageManagerCheckVariableReadsAWorkspaceWithNoManager(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"package.json":     `{"name":"r","workspaces":["p/*"]}`,
		"p/a/package.json": `{"name":"a","scripts":{"build":"echo a"}}`,
		"shinsoku.json":    `{"tasks": {"build": {}}}`,
	})
	if r := cli(t, newEnv(t, dir), "ls"); r.code != app.ExitUsage || !strings.Contains(r.stderr, "packageManager") {
		t.Fatalf("without the variable: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	r := cli(t, newEnv(t, dir, "TURBO_DANGEROUSLY_DISABLE_PACKAGE_MANAGER_CHECK=true"), "ls")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "a#build") || !strings.Contains(r.stdout, "npm") {
		t.Fatalf("with the variable: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
}
