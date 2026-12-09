package app_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/config/schemadoc/schematest"
	"github.com/versatile-sh/shinsoku/port"
)

const explainConfig = `{
  "cache": {"agreements": 1},
  "tools": ["cat tool.txt"],
  "tasks": {
    "build": {"command": "true", "inputs": ["src/**"], "env": ["FOO"], "outputs": []},
    "test": {"command": "true", "dependsOn": ["build"], "inputs": ["src/**"], "outputs": []}
  }
}
`

const secretValue = "secret-value-1"

func explainProject(t *testing.T) (string, app.Env) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"shinsoku.json": explainConfig, ".gitignore": ".shinsoku/\n", "tool.txt": "t1\n",
		"src/a.go": "a\n", "src/b.go": "b\n",
	})
	git(t, dir, "init", "-q", "-b", "main")
	commitChange(t, dir, "init")
	return dir, newEnv(t, dir, "FOO="+secretValue)
}

func stored(t *testing.T, env app.Env) string {
	t.Helper()
	r := cli(t, env, "run", "--json")
	if r.code != app.ExitOK {
		t.Fatalf("run: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	return runReport(t, r).Name
}

func TestExplainNamesEachClassOfChangeSinceTheLastEntry(t *testing.T) {
	cases := map[string]struct {
		task   string
		change func(t *testing.T, dir string) []string
		want   []string
	}{
		"a file changed": {"build", func(t *testing.T, dir string) []string {
			t.Helper()
			writeFile(t, dir, "src/a.go", "a2\n")
			return nil
		}, []string{"src/a.go changed"}},
		"a file deleted": {"build", func(t *testing.T, dir string) []string {
			t.Helper()
			if err := os.Remove(filepath.Join(dir, "src", "b.go")); err != nil {
				t.Fatal(err)
			}
			return nil
		}, []string{"src/b.go deleted"}},
		"a file added": {"build", func(t *testing.T, dir string) []string {
			t.Helper()
			writeFile(t, dir, "src/c.go", "c\n")
			return nil
		}, []string{"src/c.go added"}},
		"a variable changed": {"build", func(t *testing.T, _ string) []string {
			t.Helper()
			return []string{"FOO=another-value"}
		}, []string{"variable FOO changed"}},
		"a variable gone": {"build", func(t *testing.T, _ string) []string {
			t.Helper()
			return []string{"FOO="}
		}, []string{"variable FOO changed"}},
		"a need's key": {"test", func(t *testing.T, dir string) []string {
			t.Helper()
			writeFile(t, dir, "src/a.go", "a2\n")
			return nil
		}, []string{"need build changed", "src/a.go changed"}},
		"the command": {"test", func(t *testing.T, dir string) []string {
			t.Helper()
			writeFile(t, dir, "shinsoku.json", strings.Replace(explainConfig, `"test": {"command": "true"`, `"test": {"command": "true && true"`, 1))
			return nil
		}, []string{"command changed"}},
		"a tool's output": {"build", func(t *testing.T, dir string) []string {
			t.Helper()
			writeFile(t, dir, "tool.txt", "t2\n")
			return nil
		}, []string{`tool "cat tool.txt" changed`}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir, env := explainProject(t)
			run := stored(t, env)
			extra := c.change(t, dir)
			vars := []string{"FOO=" + secretValue}
			if extra != nil {
				vars = extra
			}
			env = newEnv(t, dir, vars...)
			r := cli(t, env, "explain", c.task)
			if r.code != app.ExitOK || !strings.Contains(r.stdout, c.task+"  miss: changed since the entry of run "+run) {
				t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
			}
			for _, want := range c.want {
				if !strings.Contains(r.stdout, "  "+want+"\n") {
					t.Errorf("no %q in\n%s", want, r.stdout)
				}
			}
			for _, leak := range []string{secretValue, "another-value"} {
				if strings.Contains(r.stdout+r.stderr, leak) {
					t.Errorf("explain printed a variable's value %q:\n%s", leak, r.stdout)
				}
			}
		})
	}
}

func TestExplainSaysHitMissAndWhichRunItComparesWith(t *testing.T) {
	dir, env := explainProject(t)
	none := cli(t, env, "explain", "build")
	if none.code != app.ExitOK || !strings.Contains(none.stdout, "build  miss: no earlier entry of this task kept its key components") {
		t.Fatalf("%d\n%s%s", none.code, none.stdout, none.stderr)
	}
	first := stored(t, env)
	hit := cli(t, env, "explain", "build")
	if hit.code != app.ExitOK || !strings.Contains(hit.stdout, "build  hit in the local cache: the entry of run "+first+" holds this key, so nothing changed") {
		t.Fatalf("%d\n%s%s", hit.code, hit.stdout, hit.stderr)
	}
	writeFile(t, dir, "src/a.go", "a2\n")
	second := stored(t, env)
	writeFile(t, dir, "src/b.go", "b2\n")
	latest := cli(t, env, "explain", "build")
	if !strings.Contains(latest.stdout, "since the entry of run "+second) || !strings.Contains(latest.stdout, "  src/b.go changed\n") || strings.Contains(latest.stdout, "src/a.go") {
		t.Fatalf("the latest entry is the base:\n%s%s", latest.stdout, latest.stderr)
	}
	older := cli(t, env, "explain", "build", "--against", first)
	if !strings.Contains(older.stdout, "since the entry of run "+first) || !strings.Contains(older.stdout, "  src/a.go changed\n") || !strings.Contains(older.stdout, "  src/b.go changed\n") {
		t.Fatalf("a named run is the base:\n%s%s", older.stdout, older.stderr)
	}
	if lost := cli(t, env, "explain", "build", "--against=nope"); !strings.Contains(lost.stdout, "run nope stored no entry of this task with its key components") {
		t.Fatalf("%s%s", lost.stdout, lost.stderr)
	}
	if remote := cli(t, env, "explain", "build", "--against", "remote"); remote.code != app.ExitOK || !strings.Contains(remote.stdout, "remote entries keep no key components") {
		t.Fatalf("%d\n%s%s", remote.code, remote.stdout, remote.stderr)
	}
}

func TestExplainJSONIsVersionedAndListedBySchema(t *testing.T) {
	dir, env := explainProject(t)
	stored(t, env)
	writeFile(t, dir, "src/a.go", "a2\n")
	r := cli(t, env, "explain", "test", "build", "--json")
	var v any
	if err := json.Unmarshal([]byte(r.stdout), &v); err != nil || r.code != app.ExitOK {
		t.Fatalf("%d %v\n%s%s", r.code, err, r.stdout, r.stderr)
	}
	doc := publishedSchema(t, env, "explain")
	if problems := schematest.Validate(doc, v, false); len(problems) > 0 {
		t.Fatalf("%v\n%s", problems, r.stdout)
	}
	out := v.(map[string]any)
	tasks := out["tasks"].([]any)
	if out["schema"] != float64(1) || out["gate"] != "check" || out["against"] != "local" || len(tasks) != 2 {
		t.Fatalf("%s", r.stdout)
	}
	for _, task := range tasks {
		m := task.(map[string]any)
		if m["status"] != "miss" || len(m["differences"].([]any)) == 0 {
			t.Errorf("%v", m)
		}
	}
	list := cli(t, env, "schema", "--json")
	if !strings.Contains(list.stdout, `"name": "explain"`) {
		t.Fatalf("schema does not list explain:\n%s", list.stdout)
	}
}

func TestNoVariableValueIsStoredOrPrinted(t *testing.T) {
	dir, env := explainProject(t)
	stored(t, env)
	root := filepath.Join(dir, ".shinsoku", "cache", "components")
	var files int
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), secretValue) {
			t.Errorf("%s holds a variable's value", path)
		}
		if !strings.Contains(string(data), `"FOO"`) && strings.Contains(path, "components") && strings.Contains(string(data), `"step":"build"`) {
			t.Errorf("%s does not name the variable FOO: %s", path, data)
		}
		return nil
	})
	if err != nil || files != 2 {
		t.Fatalf("%d component files, err %v", files, err)
	}
	env = newEnv(t, dir, "FOO=another-value")
	for _, args := range [][]string{{"explain", "build"}, {"explain", "build", "--json"}, {"run", "build", "--why"}} {
		r := cli(t, env, args...)
		if strings.Contains(r.stdout+r.stderr, secretValue) || strings.Contains(r.stdout+r.stderr, "another-value") {
			t.Errorf("%v printed a variable's value:\n%s%s", args, r.stdout, r.stderr)
		}
	}
}

func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out[path] = info.ModTime().String() + "|" + info.Mode().String()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAServedHitStoresAndReadsNothingForExplain(t *testing.T) {
	dir, env := explainProject(t)
	root := filepath.Join(dir, ".shinsoku", "cache", "components")
	served := false
	for i := range 6 {
		writeFile(t, dir, "NOTES.md", strings.Repeat("n", i+1)+"\n")
		commitChange(t, dir, "notes")
		before := snapshot(t, root)
		r := runReport(t, cli(t, env, "run", "--json"))
		got := cacheDecisions(r)
		if got["build"] != "served/cached" || got["test"] != "served/cached" {
			continue
		}
		served = true
		if after := snapshot(t, root); !reflect.DeepEqual(before, after) {
			t.Fatalf("a served hit changed the stored components:\n%v\n%v", before, after)
		}
		break
	}
	if !served {
		t.Fatal("no run served both tasks from the cache")
	}
	for i := range reflect.TypeFor[port.CacheEntry]().NumField() {
		if name := reflect.TypeFor[port.CacheEntry]().Field(i).Name; strings.Contains(name, "Component") {
			t.Errorf("CacheEntry carries %s: every hit would decode it", name)
		}
	}
}

func TestRunWhyPrintsTheFirstChangeNextToEachMiss(t *testing.T) {
	dir, env := explainProject(t)
	stored(t, env)
	writeFile(t, dir, "src/a.go", "a2\n")
	r := cli(t, env, "run", "build", "--why")
	out := r.stdout + r.stderr
	if r.code != app.ExitOK || !strings.Contains(out, "why      build  src/a.go changed\n") {
		t.Fatalf("%d\n%s", r.code, out)
	}
	plain := cli(t, env, "run", "build")
	if strings.Contains(plain.stdout+plain.stderr, "why      ") {
		t.Fatalf("why is off without the flag:\n%s%s", plain.stdout, plain.stderr)
	}
}

func TestCacheClearForgetsTheStoredComponents(t *testing.T) {
	dir, env := explainProject(t)
	stored(t, env)
	if r := cli(t, env, "cache", "clear"); r.code != app.ExitOK {
		t.Fatalf("%d %s%s", r.code, r.stdout, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, ".shinsoku", "cache", "components")); !os.IsNotExist(err) {
		t.Fatalf("components survive cache clear: %v", err)
	}
	writeFile(t, dir, "src/a.go", "a2\n")
	if r := cli(t, env, "explain", "build"); !strings.Contains(r.stdout, "no earlier entry of this task kept its key components") {
		t.Fatalf("%s%s", r.stdout, r.stderr)
	}
}

func TestOnlyTheLatestComponentsOfATaskAreKept(t *testing.T) {
	dir, env := explainProject(t)
	for i := range 12 {
		writeFile(t, dir, "src/a.go", strings.Repeat("x", i+1)+"\n")
		stored(t, env)
	}
	var kept int
	_ = filepath.WalkDir(filepath.Join(dir, ".shinsoku", "cache", "components"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".json") {
			kept++
		}
		return nil
	})
	if kept > 16 {
		t.Fatalf("%d component files kept for two tasks; at most 8 each", kept)
	}
}

func TestExplainRefusesWhatItCannotExplain(t *testing.T) {
	dir, env := explainProject(t)
	for args, want := range map[string]string{
		"explain":                     "explain takes the task to explain",
		"explain nope":                `no task "nope"`,
		"explain build --no-cache":    "has no cache to explain",
		"explain build --against":     "--against needs local, remote or the name of a run",
		"explain build --dry":         "explain takes no --dry or --graph",
		"explain build --unknownflag": "unknownflag",
	} {
		r := cli(t, env, strings.Fields(args)...)
		if r.code != app.ExitUsage || !strings.Contains(r.stderr, want) {
			t.Errorf("%s: %d %s", args, r.code, r.stderr)
		}
	}
	writeFile(t, dir, "shinsoku.json", `{"tasks": {"a": {"command": "true"}}}`)
	if r := cli(t, env, "explain", "a"); r.code != app.ExitUsage || !strings.Contains(r.stderr, "has no cache to explain") {
		t.Errorf("%d %s", r.code, r.stderr)
	}
}
