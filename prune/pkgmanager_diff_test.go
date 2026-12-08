//go:build prunediff && linux

package prune_test

import (
	"context"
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
				json := filepath.Join(ours, prune.JSONDir)
				spawn(t, json, installs[name])
				layer(t, filepath.Join(ours, prune.FullDir), json)
				if got := spawn(t, json, []string{"node", "apps/web/index.js"}); strings.TrimSpace(got) != "abdcd" {
					t.Errorf("apps/web printed %q", got)
				}
			})
		}
	}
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
