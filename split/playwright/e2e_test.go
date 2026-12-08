package playwright_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/split/playwright"
)

func TestPlaywrightEndToEnd(t *testing.T) {
	if os.Getenv("SHINSOKU_PLAYWRIGHT_E2E") != "1" && os.Getenv("SHINSOKU_SKIP_PLAYWRIGHT_E2E") == "" {
		t.Skip("SHINSOKU_PLAYWRIGHT_E2E is not 1: skipping the Playwright install")
	}
	dir := t.TempDir()
	copyProject(t, dir)
	install(t, dir)

	pw, err := playwright.New(playwright.Exec())
	if err != nil {
		t.Fatal(err)
	}
	plan, err := pw.Plan(context.Background(), playwright.Options{
		Dir: dir, Projects: []string{"alpha", "beta"}, Count: 2, Level: playwright.LevelFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Balanced || len(plan.Tests) == 0 || len(plan.Shards) != 2 {
		t.Fatalf("plan balanced %v tests %d shards %d", plan.Balanced, len(plan.Tests), len(plan.Shards))
	}
	home := map[string]int{}
	for i, shard := range plan.Shards {
		for _, id := range shard.IDs {
			file := fileOf(t, plan.Tests, id)
			if prev, ok := home[file]; ok && prev != i {
				t.Fatalf("%s split across shards", file)
			}
			home[file] = i
		}
	}

	var reports [][]byte
	for _, shard := range plan.Shards {
		path := filepath.Join(dir, "shard.txt")
		cmd, err := plan.Select(shard.Index, path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(cmd, " "), "--test-list") {
			t.Fatalf("command %q", cmd)
		}
		out, err := playwright.Exec().Run(context.Background(), dir, cmd[0], cmd[1:]...)
		if err != nil {
			t.Fatalf("shard %d: %v\n%s", shard.Index, err, out)
		}
		reports = append(reports, out)
	}
	planned := make([]string, len(plan.Tests))
	for i, test := range plan.Tests {
		planned[i] = test.ID
	}
	if err := playwright.Check(planned, reports); err != nil {
		t.Fatal(err)
	}
	times, err := playwright.ReadTimes(reports)
	if err != nil {
		t.Fatal(err)
	}
	if len(times) != len(planned) {
		t.Fatalf("times %d planned %d", len(times), len(planned))
	}
	var retried int
	for _, timing := range times {
		if timing.Duration <= 0 {
			t.Fatalf("duration %+v", timing)
		}
		if timing.Retries > 0 {
			retried++
			if timing.Retries != 1 {
				t.Fatalf("retries %+v", timing)
			}
		}
	}
	if retried == 0 {
		t.Fatal("no retried test")
	}
}

func fileOf(t *testing.T, tests []playwright.Test, id string) string {
	t.Helper()
	for _, test := range tests {
		if test.ID == id {
			return test.Project + "\x00" + test.File
		}
	}
	t.Fatalf("missing %s", id)
	return ""
}

func copyProject(t *testing.T, dest string) {
	t.Helper()
	root := filepath.Join("testdata", "project")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		defer out.Close()
		_, err = io.Copy(out, in)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func install(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "npm", "ci", "--no-fund", "--no-audit")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("npm ci: %v\n%s", err, out)
	}
}

func TestExecRejectsAMissingProgram(t *testing.T) {
	_, err := playwright.Exec().Run(t.Context(), t.TempDir(), "shinsoku-playwright-missing")
	if !errors.Is(err, playwright.ErrInvalidInput) {
		t.Fatalf("program: %v", err)
	}
	_, err = playwright.Exec().Run(t.Context(), t.TempDir(), "npx", "--no-install", "shinsoku-playwright-missing")
	if err == nil || errors.Is(err, playwright.ErrInvalidInput) {
		t.Fatalf("npx: %v", err)
	}
}
