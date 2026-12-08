//go:build turbodiff

package app_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var cacheModesFixture = map[string]string{
	"package.json":          `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["apps/*"]}`,
	"package-lock.json":     `{"name":"root","lockfileVersion":3,"requires":true,"packages":{}}`,
	"apps/web/package.json": `{"name":"web","version":"1.0.0","scripts":{"build":"echo building"}}`,
	"apps/web/src/index.js": "1\n",
	"turbo.json":            `{"tasks":{"build":{}}}`,
	"shinsoku.json":         `{"cache":{"agreements":1},"tasks":{"build":{}}}`,
	".gitignore":            "node_modules/\n.turbo/\n.shinsoku/\n",
	"notes.txt":             "n\n",
}

func TestCacheFlagsHitAndMissLikeTurborepo(t *testing.T) {
	if _, err := exec.LookPath("npm"); err != nil {
		t.Fatal("the comparison runs the scripts with npm, which is not on PATH")
	}
	seen := map[string][]bool{}
	for _, tool := range []string{"turbo", "shinsoku"} {
		dir, _ := jsProject(t, cacheModesFixture)
		git(t, dir, "init", "-q", "-b", "main")
		git(t, dir, "add", "-A")
		git(t, dir, "-c", "user.email=a@b", "-c", "user.name=x", "commit", "-q", "-m", "init")
		env := newEnv(t, dir)
		round := 0
		probe := func(flags ...string) bool {
			round++
			if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte{byte('0' + round)}, 0o644); err != nil {
				t.Fatal(err)
			}
			if tool == "turbo" {
				cmd := turboCommand(append([]string{"run", "build", "--concurrency=1"}, flags...)...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1")
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("turbo %v: %v\n%s", flags, err, out)
				}
				return strings.Contains(string(out), "cache hit")
			}
			r := cli(t, env, append([]string{"run", "build"}, flags...)...)
			if r.code != 0 {
				t.Fatalf("shinsoku %v: %d %s %s", flags, r.code, r.stdout, r.stderr)
			}
			return strings.Contains(r.stdout, "cached   ")
		}
		for range 3 {
			probe()
		}
		var got []bool
		got = append(got, probe("--cache=local:r"), probe("--cache="), probe("--cache=local:w"))
		if err := os.WriteFile(filepath.Join(dir, "apps", "web", "src", "index.js"), []byte("2\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		got = append(got, probe("--cache=local:r"), probe())
		seen[tool] = got
	}
	t.Logf("hit per probe: turbo %v, shinsoku %v", seen["turbo"], seen["shinsoku"])
	if !slices.Equal(seen["turbo"], seen["shinsoku"]) || !seen["turbo"][0] {
		t.Errorf("hit per probe (read-only, off, write-only, read-only after a change, default): turbo %v, shinsoku %v", seen["turbo"], seen["shinsoku"])
	}
}
