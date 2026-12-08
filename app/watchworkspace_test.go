package app_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/app"
)

const watchNPM = `#!/bin/sh
[ "$1" = run ] || exit 9
echo "$(basename "$PWD") $2" >> "$ORDER_LOG"
if [ "$2" = lint ] && [ -e FAIL ]; then exit 1; fi
if [ "$2" = build ]; then mkdir -p dist && date +%s%N > dist/out.txt; fi
`

func watchWorkspace(t *testing.T, buildInputs, lintInputs string) (string, []string) {
	t.Helper()
	files := map[string]string{
		"package.json":                `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["packages/*","apps/*"]}`,
		"package-lock.json":           npmLock("1.0.0", "1.0.0"),
		"packages/ui/package.json":    `{"name":"@acme/ui","version":"1.0.0","scripts":{"build":"x","lint":"x"}}`,
		"packages/ui/src/index.ts":    "1\n",
		"packages/ui/README.md":       "ui\n",
		"packages/util/package.json":  `{"name":"util","version":"1.0.0","scripts":{"lint":"x"},"dependencies":{"left-pad":"^1.0.0"}}`,
		"packages/util/src/index.ts":  "1\n",
		"apps/web/package.json":       `{"name":"web","version":"1.0.0","dependencies":{"@acme/ui":"*","util":"workspace:*"},"scripts":{"build":"x","lint":"x"}}`,
		"apps/web/src/index.ts":       "1\n",
		"shinsoku.json":               `{"tasks":{"build":{"dependsOn":["^build"],"outputs":["dist/**"]` + buildInputs + `},"lint":{"dependsOn":["build"]` + lintInputs + `}}}`,
		"tsconfig.base.json":          "{}\n",
		"node_modules/left-pad/a.js":  "1\n",
		"packages/ui/node_modules/.x": "1\n",
	}
	dir, extra := jsProject(t, files)
	bin := strings.TrimSuffix(strings.TrimPrefix(extra[0], "PATH="), ":"+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(watchNPM), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, extra
}

type watching struct {
	t     *testing.T
	out   *lockedBuffer
	extra []string
	dir   string
}

func startWatch(t *testing.T, dir string, extra []string, args ...string) *watching {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	w := &watching{t: t, out: &lockedBuffer{}, extra: extra, dir: dir}
	done := make(chan int, 1)
	go func() {
		done <- app.Run(ctx, newEnv(t, dir, extra...), append([]string{"watch", "--interval", "20ms", "--debounce", "50ms"}, args...), w.out, w.out)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case code := <-done:
			if code != app.ExitOK {
				t.Errorf("exit %d after Ctrl-C\n%s", code, w.out.String())
			}
		case <-time.After(20 * time.Second):
			t.Errorf("watch did not stop\n%s", w.out.String())
		}
	})
	return w
}

func (w *watching) log() []string {
	data, _ := os.ReadFile(strings.TrimPrefix(w.extra[1], "ORDER_LOG="))
	return strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(data)), " ", ":"))
}

func (w *watching) finished() int {
	n := 0
	for line := range strings.Lines(w.out.String()) {
		if unit, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "ok       "); ok && !strings.Contains(unit, "  ") {
			n++
		}
	}
	return n
}

func (w *watching) failed() int {
	n := 0
	for line := range strings.Lines(w.out.String()) {
		if strings.HasPrefix(line, "FAIL     ") && strings.HasSuffix(line, "  a step failed\n") {
			n++
		}
	}
	return n
}

func (w *watching) edit(name, body string, runs int) []string {
	w.t.Helper()
	if err := os.Truncate(strings.TrimPrefix(w.extra[1], "ORDER_LOG="), 0); err != nil {
		w.t.Fatal(err)
	}
	before := w.finished()
	writeFiles(w.t, w.dir, map[string]string{name: body})
	waitFor(w.t, "the runs after editing "+name, func() bool { return w.finished() >= before+runs })
	return w.log()
}

func sameSet(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))) {
		t.Fatalf("%s reran %v, want %v", what, got, want)
	}
}

func before(t *testing.T, log []string, first, then string) {
	t.Helper()
	if i, j := slices.Index(log, first), slices.Index(log, then); i < 0 || j < 0 || i > j {
		t.Fatalf("%s did not run before %s: %v", first, then, log)
	}
}

func TestWatchByPackageRerunsTheChangedPackageAndItsDependentsInOrder(t *testing.T) {
	dir, extra := watchWorkspace(t, "", "")
	w := startWatch(t, dir, extra)
	waitFor(t, "the first runs", func() bool { return w.finished() >= 2 })
	if runtime.GOOS == "linux" && strings.Contains(w.out.String(), "scanning it instead") {
		t.Fatalf("watch fell back to scanning the tree on Linux:\n%s", w.out.String())
	}
	sameSet(t, "the first run", w.log(), []string{"ui:build", "ui:lint", "util:lint", "web:build", "web:lint"})

	got := w.edit("packages/ui/src/index.ts", "2\n", 1)
	sameSet(t, "an edit in ui", got, []string{"ui:build", "ui:lint", "web:build", "web:lint"})
	before(t, got, "ui:build", "web:build")
	before(t, got, "web:build", "web:lint")

	got = w.edit("packages/util/src/index.ts", "2\n", 2)
	sameSet(t, "an edit in util, after the outputs of the ui run were written", got, []string{"util:lint", "ui:build", "web:build", "web:lint"})

	got = w.edit("package-lock.json", npmLock("1.0.1", "1.0.0"), 2)
	sameSet(t, "a lockfile edit that changes the closure of util", got, []string{"util:lint", "ui:build", "web:build", "web:lint"})

	writeFiles(t, dir, map[string]string{"packages/util/src/index.ts": "2\n"})
	got = w.edit("packages/ui/src/index.ts", "3\n", 1)
	sameSet(t, "a rewrite of util with the same content, then an edit in ui", got, []string{"ui:build", "ui:lint", "web:build", "web:lint"})

	if !strings.Contains(w.out.String(), "packages/ui/src/index.ts changed") {
		t.Fatalf("the rerun does not say what caused it:\n%s", w.out.String())
	}
}

func TestWatchByInputsSkipsAFileOutsideTheInputs(t *testing.T) {
	dir, extra := watchWorkspace(t, `,"inputs":["src/**"]`, `,"inputs":["src/**"]`)
	w := startWatch(t, dir, extra, "--by", "inputs")
	waitFor(t, "the first runs", func() bool { return w.finished() >= 2 })

	writeFiles(t, dir, map[string]string{"packages/ui/README.md": "outside the inputs\n"})
	got := w.edit("packages/util/src/index.ts", "2\n", 1)
	sameSet(t, "a README edit then an edit in util", got, []string{"util:lint"})

	got = w.edit("packages/ui/src/index.ts", "2\n", 1)
	sameSet(t, "an edit of an input of ui", got, []string{"ui:build", "ui:lint", "web:build", "web:lint"})
}

func TestWatchRerunsAPackageTaskWhoseInputsReachARootFile(t *testing.T) {
	for _, by := range []string{"package", "inputs"} {
		t.Run(by, func(t *testing.T) {
			dir, extra := watchWorkspace(t, `,"inputs":["$TURBO_DEFAULT$","$TURBO_ROOT$/tsconfig.base.json"]`, "")
			w := startWatch(t, dir, extra, "--by", by)
			waitFor(t, "the first runs", func() bool { return w.finished() >= 2 })
			got := w.edit("tsconfig.base.json", `{"strict":true}`+"\n", 1)
			sameSet(t, "an edit of a root file a build input names", got, []string{"ui:build", "ui:lint", "web:build", "web:lint"})
		})
	}
}

func TestWatchRerunsAFailedStepOnAChangeThatDoesNotReachIt(t *testing.T) {
	dir, extra := watchWorkspace(t, "", "")
	writeFiles(t, dir, map[string]string{"packages/ui/FAIL": "1\n"})
	w := startWatch(t, dir, extra)
	waitFor(t, "the first runs", func() bool { return w.finished() >= 1 && w.failed() >= 1 })
	if err := os.Truncate(strings.TrimPrefix(w.extra[1], "ORDER_LOG="), 0); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{"apps/web/src/index.ts": "2\n"})
	waitFor(t, "the run after an edit in web", func() bool { return w.failed() >= 2 })
	if got := w.log(); !slices.Contains(got, "ui:lint") {
		t.Fatalf("an edit in web after ui:lint failed reran %v, want ui:lint again: a red step never turns ok unseen\n%s", got, w.out.String())
	}
	if strings.Contains(w.out.String(), "ok       @acme/ui#lint web#lint\n") {
		t.Fatalf("the unit was reported ok while ui:lint is red:\n%s", w.out.String())
	}
}

func TestWatchRefusesAnUnknownBy(t *testing.T) {
	dir, extra := watchWorkspace(t, "", "")
	res := cli(t, newEnv(t, dir, extra...), "watch", "--by", "files")
	if res.code != app.ExitUsage || !strings.Contains(res.stderr, "--by") {
		t.Fatalf("%d\n%s", res.code, res.stderr)
	}
}
