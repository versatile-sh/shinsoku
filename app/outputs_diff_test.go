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

var outputsFixture = map[string]string{
	"package.json":          `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["apps/*"]}`,
	"package-lock.json":     `{"name":"root","lockfileVersion":3,"requires":true,"packages":{}}`,
	"apps/web/package.json": `{"name":"web","version":"1.0.0","scripts":{"build":"mkdir -p dist/sub && echo one > dist/a.js && echo two > dist/sub/b.js && echo build-log-line"}}`,
	"apps/web/src/index.js": "1\n",
	"turbo.json":            `{"tasks":{"build":{"outputs":["dist/**"]}}}`,
	"shinsoku.json":         `{"cache":{"agreements":1},"tasks":{"build":{"outputs":["dist/**"]}}}`,
	".gitignore":            "dist/\nnode_modules/\n.turbo/\n.shinsoku/\n",
	"notes.txt":             "n\n",
}

func listFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	slices.Sort(out)
	return out
}

func TestOutputsAreRestoredAndLogsReplayedLikeTurborepo(t *testing.T) {
	if _, err := exec.LookPath("npm"); err != nil {
		t.Fatal("the comparison runs the scripts with npm, which is not on PATH")
	}
	restored := map[string][]string{}
	replayed := map[string]bool{}
	for _, tool := range []string{"turbo", "shinsoku"} {
		dir, _ := jsProject(t, outputsFixture)
		git(t, dir, "init", "-q", "-b", "main")
		git(t, dir, "add", "-A")
		git(t, dir, "-c", "user.email=a@b", "-c", "user.name=x", "commit", "-q", "-m", "init")
		runOnce := func(round int) string {
			if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte{byte('0' + round)}, 0o644); err != nil {
				t.Fatal(err)
			}
			if tool == "turbo" {
				cmd := turboCommand("run", "build", "--concurrency=1")
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1")
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("turbo: %v\n%s", err, out)
				}
				return string(out)
			}
			env := newEnv(t, dir)
			r := cli(t, env, "run", "build")
			if r.code != 0 {
				t.Fatalf("shinsoku: %d %s %s", r.code, r.stdout, r.stderr)
			}
			logs, _ := filepath.Glob(filepath.Join(dir, ".shinsoku", "runs", "*", "steps", "*.log"))
			slices.Sort(logs)
			if len(logs) == 0 {
				return r.stdout
			}
			data, _ := os.ReadFile(logs[len(logs)-1])
			return r.stdout + string(data)
		}
		var out string
		for round := 1; round <= 3; round++ {
			if err := os.RemoveAll(filepath.Join(dir, "apps", "web", "dist")); err != nil {
				t.Fatal(err)
			}
			out = runOnce(round)
		}
		restored[tool] = listFiles(t, filepath.Join(dir, "apps", "web", "dist"))
		replayed[tool] = strings.Contains(out, "build-log-line")
	}
	if !slices.Equal(restored["turbo"], restored["shinsoku"]) || len(restored["turbo"]) != 2 {
		t.Errorf("restored files: turbo %v, shinsoku %v", restored["turbo"], restored["shinsoku"])
	}
	if !replayed["turbo"] || !replayed["shinsoku"] {
		t.Errorf("log replay: turbo %v, shinsoku %v", replayed["turbo"], replayed["shinsoku"])
	}
}
