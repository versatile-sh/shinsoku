//go:build osparity

package app_test

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/schema"
)

type systemKeys struct {
	Shinsoku       map[string]string `json:"shinsoku"`
	ShinsokuStrict map[string]string `json:"shinsokuStrict"`
	Turbo          map[string]string `json:"turbo"`
}

var parityFixture = map[string]string{
	".gitignore":                  ".shinsoku/\n.turbo/\nnode_modules/\ndist/\n",
	"package.json":                `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["packages/*","apps/*"]}`,
	"package-lock.json":           `{"name":"root","lockfileVersion":3,"requires":true,"packages":{}}`,
	"turbo.json":                  `{"tasks":{"build":{"dependsOn":["^build"],"outputs":["dist/**"]},"lint":{"inputs":["src/**"]}}}`,
	"shinsoku.json":               `{"cache":{"agreements":1},"tasks":{"build":{"dependsOn":["^build"],"outputs":["dist/**"]},"lint":{"inputs":["src/**"]}}}`,
	"packages/ui/package.json":    `{"name":"ui","version":"1.0.0","scripts":{"build":"node build.js","lint":"node lint.js"}}`,
	"packages/ui/src/index.ts":    "export const ui = 1\n",
	"packages/ui/src/deep/a.ts":   "export const a = \"a\"\n",
	"packages/ui/build.js":        "console.log('ui')\n",
	"apps/web/package.json":       `{"name":"web","version":"1.0.0","dependencies":{"ui":"*"},"scripts":{"build":"node build.js","lint":"node lint.js"}}`,
	"apps/web/src/main.ts":        "import { ui } from \"ui\"\nconsole.log(ui)\n",
	"apps/web/README.md":          "# web\n\nline two\n",
	"apps/web/public/robots.txt":  "User-agent: *\n",
	"apps/web/build.js":           "console.log('web')\n",
	"apps/web/src/nested/deep.ts": "export {}\n",
}

func TestRecordTheParityKeysOfThisSystem(t *testing.T) {
	out := os.Getenv("SHINSOKU_PARITY_OUT")
	if out == "" {
		t.Fatal("SHINSOKU_PARITY_OUT names the folder for the keys of this system")
	}
	dir, _ := jsProject(t, parityFixture)
	gitIn(t, dir, "-c", "core.autocrlf=false", "init", "-q", "-b", "main")
	gitIn(t, dir, "-c", "core.autocrlf=false", "add", "-A")
	gitIn(t, dir, "-c", "core.autocrlf=false", "commit", "-qm", "fixture")
	env := newEnv(t, dir)
	keys := systemKeys{Shinsoku: modeKeys(t, env), ShinsokuStrict: modeKeys(t, env, "--env-mode=strict"), Turbo: map[string]string{}}
	cmd := exec.CommandContext(t.Context(), turboBinary(t), "run", "build", "lint", "--dry=json")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1", "TURBO_NO_UPDATE_NOTIFIER=1")
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("turbo: %v\n%s", err, raw)
	}
	var dry struct {
		Tasks []struct {
			TaskID string `json:"taskId"`
			Hash   string `json:"hash"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(raw, &dry); err != nil {
		t.Fatal(err)
	}
	for _, task := range dry.Tasks {
		keys.Turbo[task.TaskID] = task.Hash
	}
	if len(keys.Shinsoku) < 4 || len(keys.ShinsokuStrict) < 4 || len(keys.Turbo) < 4 {
		t.Fatalf("keys: %+v", keys)
	}
	data, err := json.MarshalIndent(keys, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, runtime.GOOS+".json"), append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func modeKeys(t *testing.T, env app.Env, flags ...string) map[string]string {
	t.Helper()
	r := cli(t, env, append([]string{"run", "--dry=json"}, flags...)...)
	var out struct {
		Cache schema.CachePlan `json:"cache"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("dry %v: %v\n%s%s", flags, err, r.stdout, r.stderr)
	}
	keys := map[string]string{}
	for _, s := range out.Cache.Steps {
		if len(s.Key) == 64 {
			keys[s.ID] = s.Key
		}
	}
	return keys
}

func turboBinary(t *testing.T) string {
	t.Helper()
	prefix := os.Getenv("SHINSOKU_TURBO_PREFIX")
	if prefix == "" {
		t.Fatal("SHINSOKU_TURBO_PREFIX names the npm prefix that holds turbo")
	}
	name := "turbo"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	found, err := filepath.Glob(filepath.Join(prefix, "node_modules", "@turbo", "*", "bin", name))
	if err != nil || len(found) != 1 {
		t.Fatalf("turbo under %s: %v %v", prefix, found, err)
	}
	return found[0]
}

func TestTheParityKeysAgreeAcrossSystems(t *testing.T) {
	dir := os.Getenv("SHINSOKU_PARITY_DIR")
	if dir == "" {
		t.Fatal("SHINSOKU_PARITY_DIR names the folder that holds the keys of each system")
	}
	read := func(goos string) systemKeys {
		data, err := os.ReadFile(filepath.Join(dir, goos+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var k systemKeys
		if err := json.Unmarshal(data, &k); err != nil {
			t.Fatal(err)
		}
		if len(k.Shinsoku) < 4 || len(k.ShinsokuStrict) < 4 || len(k.Turbo) < 4 {
			t.Fatalf("%s holds too few keys to compare: %+v", goos, k)
		}
		return k
	}
	linux := read("linux")
	for _, goos := range []string{"darwin", "windows"} {
		other := read(goos)
		for name, pair := range map[string][2]map[string]string{
			"shinsoku":        {linux.Shinsoku, other.Shinsoku},
			"shinsoku strict": {linux.ShinsokuStrict, other.ShinsokuStrict},
			"turbo":           {linux.Turbo, other.Turbo},
		} {
			if !maps.Equal(pair[0], pair[1]) {
				t.Errorf("%s keys differ between linux and %s", name, goos)
				for _, id := range slices.Sorted(maps.Keys(pair[0])) {
					t.Logf("  %s  linux %s  %s %s", id, pair[0][id], goos, pair[1][id])
				}
			}
		}
	}
}
