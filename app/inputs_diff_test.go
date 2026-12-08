//go:build turbodiff

package app

import (
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"testing"
)

func TestInputFilesMatchTurborepo(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		".gitignore":                     "node_modules/\ndist/\n.env.local\n.shinsoku/\n",
		"package.json":                   `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["packages/*"]}`,
		"package-lock.json":              `{"name":"root","lockfileVersion":3,"packages":{}}`,
		"tsconfig.base.json":             `{"files":[]}` + "\n",
		"packages/ui/package.json":       `{"name":"@acme/ui","version":"1.0.0","scripts":{"build":"echo ui","docs":"echo ui","types":"echo ui"}}`,
		"packages/ui/src/index.ts":       "export const a = 1\n",
		"packages/ui/src/nested/deep.ts": "export const deep = 1\n",
		"packages/ui/src/nested/gone.ts": "export const gone = 1\n",
		"packages/ui/README.md":          "# ui\n",
		"packages/web/package.json":      `{"name":"web","version":"1.0.0","scripts":{"build":"echo web","docs":"echo web","types":"echo web"}}`,
		"packages/web/src/index.ts":      "export const w = 1\n",
		"packages/web/README.md":         "# web\n",
	}
	tasks := `{"tasks":{"build":{},"docs":{"inputs":["$TURBO_DEFAULT$","!**/*.md"]},"types":{"inputs":["$TURBO_ROOT$/tsconfig.base.json","src/**/*.ts"]}}}`
	files["turbo.json"] = tasks
	files["shinsoku.json"] = tasks
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=shinsoku@example.com", "-c", "user.name=shinsoku", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "init")
	if err := os.WriteFile(filepath.Join(dir, "packages/ui/src/extra.ts"), []byte("export const extra = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "packages/ui/dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "packages/ui/dist/out.js"), []byte("dist\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "packages/ui/.env.local"), []byte("SECRET=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "packages/ui/src/nested/gone.ts")); err != nil {
		t.Fatal(err)
	}
	env := Env{Dir: dir, Environ: os.Environ(), Registry: DefaultRegistry(os.Environ())}
	cfg, err := loadConfig(env)
	if err != nil {
		t.Fatal(err)
	}
	ours := map[string][]string{}
	for _, s := range cfg.Gates[0].Steps {
		hashed, err := resolvedInputs(t.Context(), dir, s)
		if err != nil {
			t.Fatalf("%s: %v", s.ID, err)
		}
		var paths []string
		for _, f := range hashed {
			paths = append(paths, f.Path)
		}
		slices.Sort(paths)
		ours[s.ID] = paths
	}
	cmd := turboCommand("run", "build", "docs", "types", "--dry=json")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1", "TURBO_NO_UPDATE_NOTIFIER=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("turbo: %v\n%s", err, out)
	}
	var dry struct {
		Tasks []struct {
			TaskID string                     `json:"taskId"`
			Inputs map[string]json.RawMessage `json:"inputs"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(out, &dry); err != nil {
		t.Fatal(err)
	}
	if len(dry.Tasks) == 0 || len(ours) == 0 {
		t.Fatalf("turbo %d tasks, shinsoku %d", len(dry.Tasks), len(ours))
	}
	byID := map[string]string{}
	for _, s := range cfg.Gates[0].Steps {
		byID[s.ID] = s.Dir
	}
	for _, task := range dry.Tasks {
		pkg := byID[task.TaskID]
		if pkg == "" {
			t.Errorf("turbo task %s has no shinsoku step", task.TaskID)
			continue
		}
		var theirs []string
		for p := range task.Inputs {
			theirs = append(theirs, path.Clean(path.Join(pkg, p)))
		}
		slices.Sort(theirs)
		if !slices.Equal(theirs, ours[task.TaskID]) {
			t.Errorf("%s\n turbo    %v\n shinsoku %v", task.TaskID, theirs, ours[task.TaskID])
		}
	}
}

func turboCommand(args ...string) *exec.Cmd {
	if bin := os.Getenv("SHINSOKU_TURBO"); bin != "" {
		return exec.Command(bin, args...)
	}
	return exec.Command("npx", append([]string{"-y", "turbo@2.11.14"}, args...)...)
}
