//go:build prunediff && linux

package prune_test

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/prune"
)

var installs = map[string][]string{
	"npm":   {"npm", "ci", "--ignore-scripts", "--no-audit", "--no-fund"},
	"pnpm":  {"pnpm", "install", "--frozen-lockfile", "--ignore-scripts"},
	"yarn":  {"npx", "-y", "yarn@1.22.22", "install", "--frozen-lockfile", "--ignore-scripts", "--non-interactive"},
	"berry": {"npx", "-y", "corepack@0.37.0", "yarn", "install", "--immutable", "--mode=skip-build"},
	"bun":   {"bun", "install", "--frozen-lockfile", "--ignore-scripts"},
}

func TestPrunedWorkspaceInstallsFrozenAndMatchesTurborepo(t *testing.T) {
	turbo := os.Getenv("SHINSOKU_TURBO")
	if turbo == "" {
		t.Fatal("SHINSOKU_TURBO names no turbo binary (fix: install turbo@2.11.14 and export its path)")
	}
	for _, name := range []string{"npm", "pnpm", "yarn", "berry", "bun"} {
		for _, production := range []bool{false, true} {
			label := name
			if production {
				label += "/production"
			}
			t.Run(label, func(t *testing.T) {
				src := copyFixture(t, name)
				ours := filepath.Join(t.TempDir(), "out")
				if _, err := prune.PruneJS(prune.JSOptions{Root: src, Out: ours, Targets: []string{"web"}, ConfigFiles: []string{"turbo.json"}, Docker: true, Production: production}); err != nil {
					t.Fatal(err)
				}
				args := []string{"prune", "web", "--docker", "--out-dir", filepath.Join(src, "out")}
				if production {
					args = append(args, "--production")
				}
				spawn(t, src, append([]string{turbo}, args...))
				if got, want := tree(t, ours), tree(t, filepath.Join(src, "out")); !slices.Equal(got, want) {
					t.Errorf("out/ differs from turbo prune:\n shinsoku %v\n turbo    %v", got, want)
				}
				dir := filepath.Join(ours, prune.JSONDir)
				spawn(t, dir, installs[name])
				layer(t, filepath.Join(ours, prune.FullDir), dir)
				if got := spawn(t, dir, []string{"node", "apps/web/index.js"}); strings.TrimSpace(got) != "abdcd" {
					t.Errorf("apps/web printed %q", got)
				}
			})
		}
	}
}

type patchStep struct {
	argv []string
	edit string
	json bool
}

var (
	berry    = []string{"npx", "-y", "corepack@0.37.0", "yarn"}
	mutable  = []string{"env", "YARN_ENABLE_IMMUTABLE_INSTALLS=false"}
	unfrozen = []string{"env", "npm_config_frozen_lockfile=false"}
)

var patchSteps = map[string][]patchStep{
	"pnpm": {
		{argv: []string{"pnpm", "install", "--frozen-lockfile", "--ignore-scripts"}},
		{argv: []string{"pnpm", "patch", "ms@2.1.3", "--edit-dir", "{ms}"}, edit: "ms"},
		{argv: slices.Concat(unfrozen, []string{"pnpm", "patch-commit", "{ms}"})},
		{argv: []string{"pnpm", "patch", "is-number@7.0.0", "--edit-dir", "{is-number}"}, edit: "is-number"},
		{argv: slices.Concat(unfrozen, []string{"pnpm", "patch-commit", "{is-number}"})},
		{argv: []string{"pnpm", "install", "--no-frozen-lockfile", "--ignore-scripts"}},
	},
	"berry": {
		{argv: slices.Concat(berry, []string{"install", "--immutable", "--mode=skip-build"})},
		{argv: slices.Concat(berry, []string{"patch", "ms@npm:2.1.3", "--json"}), edit: "ms", json: true},
		{argv: slices.Concat(mutable, berry, []string{"patch-commit", "-s", "{ms}"})},
		{argv: slices.Concat(mutable, berry, []string{"install", "--no-immutable", "--mode=skip-build"})},
	},
}

func TestPrunedPatchedWorkspaceInstallsFrozenWithThePatch(t *testing.T) {
	for _, name := range []string{"pnpm", "berry"} {
		t.Run(name, func(t *testing.T) {
			src := copyFixture(t, name)
			edit := t.TempDir()
			dirs := map[string]string{"ms": filepath.Join(edit, "ms"), "is-number": filepath.Join(edit, "is-number")}
			for _, step := range patchSteps[name] {
				argv := make([]string, len(step.argv))
				for i, a := range step.argv {
					for pkg, dir := range dirs {
						a = strings.ReplaceAll(a, "{"+pkg+"}", dir)
					}
					argv[i] = a
				}
				got := spawn(t, src, argv)
				if step.json {
					var out struct {
						Path string `json:"path"`
					}
					if err := json.Unmarshal([]byte(lastLine(got)), &out); err != nil || out.Path == "" {
						t.Fatalf("yarn patch --json printed %q: %v", got, err)
					}
					dirs[step.edit] = out.Path
				}
				if step.edit != "" {
					markPatched(t, filepath.Join(dirs[step.edit], "index.js"))
				}
			}
			out := filepath.Join(t.TempDir(), "out")
			if _, err := prune.PruneJS(prune.JSOptions{Root: src, Out: out, Targets: []string{"web"}, Docker: true}); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(out, prune.JSONDir)
			spawn(t, dir, installs[name])
			layer(t, filepath.Join(out, prune.FullDir), dir)
			if got := spawn(t, dir, []string{"node", "apps/web/index.js"}); strings.TrimSpace(got) != "abdcd" {
				t.Errorf("apps/web printed %q", got)
			}
			probe := "process.stdout.write(String(require(require.resolve('ms', {paths: ['packages/b']})).patched))"
			if got := spawn(t, dir, []string{"node", "-e", probe}); got != "yes" {
				t.Errorf("packages/b loads an unpatched ms: %q", got)
			}
		})
	}
}

func markPatched(t *testing.T, file string) {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, append(data, "\nmodule.exports.patched = 'yes';\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

func copyFixture(t *testing.T, name string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), name)
	if err := os.CopyFS(dst, os.DirFS(filepath.Join("..", "lockfile", "testdata", "prune", name))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "turbo.json"), []byte("{\"tasks\":{\"build\":{}}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git := []string{"git", "-C", dst, "-c", "user.email=shinsoku@example.com", "-c", "user.name=shinsoku", "-c", "commit.gpgsign=false"}
	spawn(t, dst, []string{"git", "init", "-q", dst})
	spawn(t, dst, append(slices.Clone(git), "add", "-A"))
	spawn(t, dst, append(slices.Clone(git), "commit", "-qm", "fixture"))
	return dst
}

func layer(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(to, rel)), 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func tree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		out = append(out, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func spawn(t *testing.T, dir string, argv []string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "COREPACK_ENABLE_DOWNLOAD_PROMPT=0", "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 10 * time.Second
	out, err := cmd.CombinedOutput()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if err != nil {
		t.Fatalf("%s in %s: %v\n%s", strings.Join(argv, " "), dir, err, out)
	}
	return string(out)
}
