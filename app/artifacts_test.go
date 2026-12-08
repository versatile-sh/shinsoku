package app_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/schema"
)

const buildYML = `version: 1
gates:
  check:
    cache: {agreements: 1}
    steps:
      - id: build
        run: mkdir -p dist/sub && printf built > dist/a.js && printf deep > dist/sub/c.js && chmod 755 dist/a.js && echo building-log-line
        inputs: ["src/**"]
        outputs: ["dist/**"]
      - id: use
        run: cat dist/a.js dist/sub/c.js
        needs: [build]
        inputs: ["use/**"]
`

func buildProject(t *testing.T, extra map[string]string) *cacheProject {
	t.Helper()
	files := map[string]string{"src/a.txt": "a", "use/u.txt": "u", ".gitignore": "dist/\n"}
	for k, v := range extra {
		files[k] = v
	}
	return newCacheProject(t, buildYML, files)
}

func readFile(t *testing.T, dir, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func trust(t *testing.T, p *cacheProject) {
	t.Helper()
	p.run(t)
	p.commit(2)
	if _, rep := p.run(t); byID(rep)["build"].Cache.Verdict != schema.VerdictAgree {
		t.Fatalf("the second run must agree: %+v", byID(rep)["build"].Cache)
	}
}

func TestAHitRestoresTheOutputsByteForByteAndReplaysTheLog(t *testing.T) {
	p := buildProject(t, nil)
	trust(t, p)
	if err := os.RemoveAll(filepath.Join(p.dir, "dist")); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, p.dir, map[string]string{"dist/b.js": "leftover no source produces"})
	p.commit(3)
	r, rep := p.run(t)
	build := byID(rep)["build"]
	if r.code != app.ExitOK || build.Status != schema.StatusCached || build.Cache.Decision != schema.CacheServed {
		t.Fatalf("%d %s %+v\n%s", r.code, build.Status, build.Cache, r.stderr)
	}
	if readFile(t, p.dir, "dist/a.js") != "built" || readFile(t, p.dir, "dist/sub/c.js") != "deep" {
		t.Fatal("the outputs are not back")
	}
	executable := os.FileMode(0o755)
	if runtime.GOOS == "windows" {
		executable = 0o666
	}
	if info, err := os.Stat(filepath.Join(p.dir, "dist", "a.js")); err != nil || info.Mode().Perm() != executable {
		t.Fatalf("mode: %v %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(p.dir, "dist", "b.js")); !os.IsNotExist(err) {
		t.Fatalf("a stale leftover of the output set survived the restore: %v", err)
	}
	if log := readFile(t, rep.Dir, build.Log); !strings.Contains(log, "building-log-line") || !strings.Contains(log, "nothing ran") {
		t.Fatalf("log replay:\n%s", log)
	}
	if use := byID(rep)["use"]; use.Cache.Decision == schema.CacheProducer {
		t.Fatalf("a restorable producer must be served, not rerun: %+v", use.Cache)
	}
}

func TestAHandEditedOutputIsReplacedByTheStoredOne(t *testing.T) {
	p := buildProject(t, nil)
	trust(t, p)
	writeFiles(t, p.dir, map[string]string{"dist/a.js": "hand edited"})
	p.commit(3)
	if _, rep := p.run(t); byID(rep)["build"].Cache.Decision != schema.CacheServed {
		t.Fatalf("%+v", byID(rep)["build"].Cache)
	}
	if got := readFile(t, p.dir, "dist/a.js"); got != "built" {
		t.Fatalf("dist/a.js = %q", got)
	}
}

func blobsOf(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.Contains(filepath.ToSlash(path), ".d/") {
			out = append(out, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAMissingOrCorruptStoredFileMakesTheHitRunInsteadOfServingAPass(t *testing.T) {
	for name, damage := range map[string]func(string) error{
		"missing": os.Remove,
		"corrupt": func(p string) error { return os.WriteFile(p, []byte("tampered"), 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			p := buildProject(t, nil)
			trust(t, p)
			blobs := blobsOf(t, p.env.Cache)
			var target string
			for _, b := range blobs {
				if filepath.Base(b) == "f0" {
					target = b
				}
			}
			if target == "" {
				t.Fatalf("no stored output file among %v", blobs)
			}
			if err := damage(target); err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(filepath.Join(p.dir, "dist")); err != nil {
				t.Fatal(err)
			}
			p.commit(3)
			r, rep := p.run(t)
			build := byID(rep)["build"]
			if r.code != app.ExitOK || build.Status != schema.StatusPassed || build.Cache.Decision == schema.CacheServed || !strings.Contains(build.Cache.Reason, "cannot be restored") {
				t.Fatalf("%d %s %+v\n%s", r.code, build.Status, build.Cache, r.stderr)
			}
			if readFile(t, p.dir, "dist/a.js") != "built" {
				t.Fatal("the real run did not make the output")
			}
		})
	}
}

func TestALeftoverNoRunWroteIsNeverStoredAsAnOutput(t *testing.T) {
	p := buildProject(t, map[string]string{"dist/b.js": "leftover"})
	r, rep := p.run(t)
	if r.code != app.ExitOK || byID(rep)["build"].Cache.Stored {
		t.Fatalf("%d %+v", r.code, byID(rep)["build"].Cache)
	}
	if !strings.Contains(r.stderr+r.stdout, "not stored") || !strings.Contains(r.stderr+r.stdout, "dist/b.js") {
		t.Fatalf("no explanation:\n%s%s", r.stdout, r.stderr)
	}
	if _, n, _, _ := p.status(t, "build"); n != 0 {
		t.Fatalf("%d entries", n)
	}
}

func TestAnEntryWithoutFilesIsNotServedForAStepThatDeclaresOutputs(t *testing.T) {
	p := buildProject(t, nil)
	trust(t, p)
	for _, b := range blobsOf(t, p.env.Cache) {
		if err := os.Remove(b); err != nil {
			t.Fatal(err)
		}
	}
	p.commit(3)
	_, rep := p.run(t)
	if build := byID(rep)["build"]; build.Cache.Decision == schema.CacheServed || build.Status != schema.StatusPassed {
		t.Fatalf("%s %+v", build.Status, build.Cache)
	}
}

func TestOutputLogsModesDecideWhichLiveLinesAreShown(t *testing.T) {
	p := buildProject(t, nil)
	trust(t, p)
	p.commit(3)
	hash := cli(t, p.env, "run", "--output-logs", "hash-only")
	if hash.code != app.ExitOK || !strings.Contains(hash.stdout, "hash     build  ") || strings.Contains(hash.stdout, "start    build") {
		t.Fatalf("hash-only:\n%s", hash.stdout)
	}
	p.commit(4)
	fresh := cli(t, p.env, "run", "--output-logs", "new-only")
	if fresh.code != app.ExitOK || strings.Contains(fresh.stdout, "start    build") || !strings.Contains(fresh.stdout, "cached   build") {
		t.Fatalf("new-only on a hit:\n%s", fresh.stdout)
	}
	if bad := cli(t, p.env, "run", "--output-logs", "loud"); bad.code != app.ExitUsage || !strings.Contains(bad.stderr, "hash-only, new-only") {
		t.Fatalf("%d %s", bad.code, bad.stderr)
	}
}

func TestATaskOutputLogsSettingAppliesUnlessTheFlagIsGiven(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"shinsoku.json": `{"tasks": {"quiet": {"command": "echo q", "outputLogs": "none"}, "loud": {"command": "echo l"}}}`})
	git(t, dir, "init", "-q", "-b", "main")
	env := newEnv(t, dir)
	r := cli(t, env, "run")
	if r.code != app.ExitOK || strings.Contains(r.stdout, "quiet") || !strings.Contains(r.stdout, "loud") {
		t.Fatalf("per task:\n%s", r.stdout)
	}
	r = cli(t, env, "run", "--output-logs", "full")
	if !strings.Contains(r.stdout, "quiet") {
		t.Fatalf("the flag must win:\n%s", r.stdout)
	}
}

func TestAHitLeavesOutputsThatAlreadyMatchTheEntryUntouched(t *testing.T) {
	p := buildProject(t, nil)
	trust(t, p)
	file := filepath.Join(p.dir, "dist", "a.js")
	old := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	p.commit(3)
	if _, rep := p.run(t); byID(rep)["build"].Cache.Decision != schema.CacheServed {
		t.Fatalf("%+v", byID(rep)["build"].Cache)
	}
	after, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || !after.ModTime().Equal(old) {
		t.Fatalf("an output equal to the entry was rewritten: %v -> %v", before.ModTime(), after.ModTime())
	}
}

func TestAHitRestoresAnOutputEditedToTheSameSize(t *testing.T) {
	p := buildProject(t, nil)
	trust(t, p)
	writeFiles(t, p.dir, map[string]string{"dist/a.js": "BUILT"})
	p.commit(3)
	if _, rep := p.run(t); byID(rep)["build"].Cache.Decision != schema.CacheServed {
		t.Fatalf("%+v", byID(rep)["build"].Cache)
	}
	if got := readFile(t, p.dir, "dist/a.js"); got != "built" {
		t.Fatalf("dist/a.js = %q", got)
	}
}

func TestAHitRestoresAnOutputWhoseModeChanged(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Windows file mode records no executable bit")
	}
	p := buildProject(t, nil)
	trust(t, p)
	if err := os.Chmod(filepath.Join(p.dir, "dist", "a.js"), 0o644); err != nil {
		t.Fatal(err)
	}
	p.commit(3)
	if _, rep := p.run(t); byID(rep)["build"].Cache.Decision != schema.CacheServed {
		t.Fatalf("%+v", byID(rep)["build"].Cache)
	}
	if info, err := os.Stat(filepath.Join(p.dir, "dist", "a.js")); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("mode: %v %v", info, err)
	}
}

func TestAHitRemovesAnExtraFileOfTheOutputSet(t *testing.T) {
	p := buildProject(t, nil)
	trust(t, p)
	writeFiles(t, p.dir, map[string]string{"dist/extra.js": "x"})
	p.commit(3)
	if _, rep := p.run(t); byID(rep)["build"].Cache.Decision != schema.CacheServed {
		t.Fatalf("%+v", byID(rep)["build"].Cache)
	}
	if _, err := os.Stat(filepath.Join(p.dir, "dist", "extra.js")); !os.IsNotExist(err) {
		t.Fatalf("an extra output survived: %v", err)
	}
}

func TestAServedRunDoesNotRehashTheInputsOfEveryStepThatNeedsAnother(t *testing.T) {
	var yml strings.Builder
	yml.WriteString("version: 1\ngates:\n  check:\n    cache: {agreements: 1}\n    steps:\n      - id: build\n        run: mkdir -p dist && printf built > dist/a.js\n        inputs: [\"src/**\"]\n        outputs: [\"dist/**\"]\n")
	for i := range 24 {
		fmt.Fprintf(&yml, "      - id: use%d\n        run: cat dist/a.js\n        needs: [build]\n        inputs: [\"src/**\"]\n", i)
	}
	files := map[string]string{".gitignore": "dist/\n"}
	for i := range 150 {
		files[fmt.Sprintf("src/d%d/f%d.txt", i%10, i)] = strings.Repeat("x", 64)
	}
	written := time.Now()
	p := newCacheProject(t, yml.String(), files)
	trust(t, p)
	p.commit(3)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	age := time.Since(written)
	root, err := os.Stat(p.dir)
	if err != nil {
		t.Fatal(err)
	}
	rootAge := time.Since(root.ModTime())
	r, rep := p.run(t)
	runtime.ReadMemStats(&after)
	if byID(rep)["use23"].Cache.Decision != schema.CacheServed {
		t.Fatalf("%+v", byID(rep)["use23"].Cache)
	}
	got := after.TotalAlloc - before.TotalAlloc
	t.Logf("served run: %d bytes, %d allocations, inputs written %s and the project folder last changed %s before it, keys planned again: %v, %d environment bytes", got, after.Mallocs-before.Mallocs, age, rootAge, strings.Contains(r.stdout+r.stderr, "so they are planned again"), len(strings.Join(p.env.Environ, "")))
	runtime.GC()
	runtime.ReadMemStats(&before)
	p.run(t)
	runtime.ReadMemStats(&after)
	t.Logf("next served run, %s after the inputs were written: %d bytes", time.Since(written), after.TotalAlloc-before.TotalAlloc)
	if got > 12<<20 {
		t.Fatalf("a served run allocated %d bytes", got)
	}
}
