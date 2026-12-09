package app_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

const envProject = `{
  "globalEnv": ["GLOBAL_*"],
  "globalPassThroughEnv": ["GPASS"],
  "cache": {"agreements": 1},
  "tasks": {
    "t": {"command": "env | sort > seen.txt", "inputs": ["src/**"], "env": ["NEXT_PUBLIC_*", "!NEXT_PUBLIC_SKIP"], "passThroughEnv": ["PASS"]}
  }
}`

func envProjectWith(t *testing.T, extra ...string) *cacheProject {
	t.Helper()
	p := newCacheProject(t, "", map[string]string{"src/a": "a", "shinsoku.json": envProject})
	if err := os.Remove(filepath.Join(p.dir, "shinsoku.yml")); err != nil {
		t.Fatal(err)
	}
	p.setEnviron(append(slices.Clone(os.Environ()), extra...))
	return p
}

func (p *cacheProject) setEnviron(environ []string) {
	repo := p.env.Registry.Repo
	p.env.Environ = environ
	p.env.Registry = app.DefaultRegistry(environ)
	p.env.Registry.Repo = repo
}

func TestDeclaredAndPassThroughVariablesDecideWhatTheKeyHashes(t *testing.T) {
	base := os.Environ()
	p := envProjectWith(t, "GLOBAL_A=1", "NEXT_PUBLIC_X=1", "NEXT_PUBLIC_SKIP=1", "PASS=1", "GPASS=1", "OTHER=1")
	key := func(extra ...string) string {
		t.Helper()
		p.setEnviron(append(slices.Clone(base), extra...))
		return planKeys(t, p.env)["t"].Key
	}
	start := []string{"GLOBAL_A=1", "NEXT_PUBLIC_X=1", "NEXT_PUBLIC_SKIP=1", "PASS=1", "GPASS=1", "OTHER=1"}
	ref := key(start...)
	if ref == "" {
		t.Fatal("no key")
	}
	with := func(name, value string) []string {
		out := slices.DeleteFunc(slices.Clone(start), func(kv string) bool { return strings.HasPrefix(kv, name+"=") })
		return append(out, name+"="+value)
	}
	for name, wantSame := range map[string]bool{"PASS": true, "GPASS": true, "GLOBAL_A": false, "NEXT_PUBLIC_X": false, "NEXT_PUBLIC_SKIP": true, "OTHER": true} {
		if got := key(with(name, "2")...) == ref; got != wantSame {
			t.Errorf("loose: %s changed, key unchanged = %v, want %v", name, got, wantSame)
		}
	}
	strict := func(extra []string) string {
		t.Helper()
		p.setEnviron(append(slices.Clone(base), extra...))
		return planKeys2(t, p, "--env-mode=strict")
	}
	sref := strict(start)
	for name, wantSame := range map[string]bool{"PASS": true, "GPASS": true, "GLOBAL_A": false, "NEXT_PUBLIC_X": false, "NEXT_PUBLIC_SKIP": true, "OTHER": true} {
		if got := strict(with(name, "2")) == sref; got != wantSame {
			t.Errorf("strict: %s changed, key unchanged = %v, want %v", name, got, wantSame)
		}
	}
}

func planKeys2(t *testing.T, p *cacheProject, flags ...string) string {
	t.Helper()
	r := cli(t, p.env, append([]string{"run", "--dry=json"}, flags...)...)
	if r.code != app.ExitOK {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
	}
	i := strings.Index(r.stdout, `"key": "`)
	if i < 0 {
		i = strings.Index(r.stdout, `"key":"`)
		if i < 0 {
			t.Fatalf("no key in %s", r.stdout)
		}
		return r.stdout[i+7 : i+7+64]
	}
	return r.stdout[i+8 : i+8+64]
}

func TestAStrictStepSeesOnlyBaseDeclaredAndPassedVariables(t *testing.T) {
	p := envProjectWith(t, "GLOBAL_A=1", "NEXT_PUBLIC_X=1", "PASS=1", "GPASS=1", "UNDECLARED_ONE=1")
	if r := cli(t, p.env, "run", "--env-mode", "strict"); r.code != app.ExitOK {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
	}
	seen, err := os.ReadFile(filepath.Join(p.dir, "seen.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"GLOBAL_A=1", "NEXT_PUBLIC_X=1", "PASS=1", "GPASS=1", "PATH="} {
		if !strings.Contains(string(seen), want) {
			t.Errorf("strict hid %s:\n%s", want, seen)
		}
	}
	if strings.Contains(string(seen), "UNDECLARED_ONE") {
		t.Errorf("strict leaked an undeclared variable:\n%s", seen)
	}
	if err := os.Remove(filepath.Join(p.dir, "seen.txt")); err != nil {
		t.Fatal(err)
	}
	if r := cli(t, p.env, "run", "--force", "--env-mode=loose"); r.code != app.ExitOK {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
	}
	seen, _ = os.ReadFile(filepath.Join(p.dir, "seen.txt"))
	if !strings.Contains(string(seen), "UNDECLARED_ONE=1") {
		t.Errorf("loose hid a variable:\n%s", seen)
	}
}

func TestEnvModeRejectsAnUnknownMode(t *testing.T) {
	p := envProjectWith(t)
	if r := cli(t, p.env, "run", "--env-mode=paranoid"); r.code != app.ExitUsage || !strings.Contains(r.stderr, "use loose or strict") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}

func TestStrictModeInfersTheDeclaredPrefixesOfAFrameworkTheTaskDirDependsOn(t *testing.T) {
	p := envProjectWith(t, "VITE_KEY=1", "NEXT_PUBLIC_X=1", "UNRELATED=1")
	writeFiles(t, p.dir, map[string]string{"package.json": `{"devDependencies": {"vite": "5.0.0"}}`})
	if r := cli(t, p.env, "run", "--env-mode=strict"); r.code != app.ExitOK {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
	}
	seen, err := os.ReadFile(filepath.Join(p.dir, "seen.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(seen), "VITE_KEY=1") || strings.Contains(string(seen), "UNRELATED") {
		t.Errorf("inferred prefixes wrong:\n%s", seen)
	}
}

func TestAKeyNeverHashesTheBaseVariablesInEitherMode(t *testing.T) {
	base := slices.DeleteFunc(slices.Clone(os.Environ()), func(kv string) bool {
		return strings.HasPrefix(kv, "SHELL=") || strings.HasPrefix(kv, "SYSTEMROOT=")
	})
	p := envProjectWith(t)
	for _, mode := range []string{"--env-mode=loose", "--env-mode=strict"} {
		key := func(name, value string) string {
			t.Helper()
			environ := slices.DeleteFunc(slices.Clone(base), func(kv string) bool { return strings.HasPrefix(kv, name+"=") })
			p.setEnviron(append(environ, name+"="+value))
			return planKeys2(t, p, mode)
		}
		for name, values := range map[string][2]string{
			"PATH":       {os.Getenv("PATH"), t.TempDir() + string(os.PathListSeparator) + os.Getenv("PATH")},
			"SHELL":      {"/bin/sh", "/bin/bash"},
			"SYSTEMROOT": {"C:\\Windows", "D:\\Windows"},
		} {
			if key(name, values[0]) != key(name, values[1]) {
				t.Errorf("%s: %s changed the key", mode, name)
			}
		}
	}
}

func TestLooseModeHashesTheInferredPrefixesOfAFramework(t *testing.T) {
	p := envProjectWith(t)
	writeFiles(t, p.dir, map[string]string{"package.json": `{"devDependencies": {"vite": "5.0.0"}}`})
	key := func(extra ...string) string {
		t.Helper()
		p.setEnviron(append(slices.Clone(os.Environ()), extra...))
		return planKeys2(t, p, "--env-mode=loose")
	}
	ref := key("VITE_KEY=1", "UNRELATED=1")
	if key("VITE_KEY=2", "UNRELATED=1") == ref {
		t.Error("loose: an inferred VITE_ variable changed and the key did not")
	}
	if key("VITE_KEY=1", "UNRELATED=2") != ref {
		t.Error("loose: an undeclared variable changed the key")
	}
	off := func(value string) string {
		t.Helper()
		p.setEnviron(append(slices.Clone(os.Environ()), "VITE_KEY="+value))
		return planKeys2(t, p, "--env-mode=loose", "--framework-inference=false")
	}
	if off("1") != off("2") {
		t.Error("loose without framework inference: VITE_KEY changed the key")
	}
}

func TestHomeReachesAStrictTaskWithoutEnteringItsKey(t *testing.T) {
	homes := [2]string{t.TempDir(), t.TempDir()}
	base := slices.DeleteFunc(slices.Clone(os.Environ()), func(kv string) bool { return strings.HasPrefix(strings.ToUpper(kv), "HOME=") })
	p := envProjectWith(t)
	var keys [2]string
	for i, home := range homes {
		p.setEnviron(append(slices.Clone(base), "HOME="+home))
		keys[i] = planKeys2(t, p, "--env-mode=strict")
	}
	if keys[0] != keys[1] {
		t.Fatalf("HOME changed a strict key: %s and %s", keys[0], keys[1])
	}
	if r := cli(t, p.env, "run", "--env-mode=strict"); r.code != app.ExitOK {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
	}
	seen, err := os.ReadFile(filepath.Join(p.dir, "seen.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && !strings.Contains(string(seen), "HOME="+homes[1]+"\n") {
		t.Fatalf("a strict task did not get HOME=%s:\n%s", homes[1], seen)
	}
	if runtime.GOOS == "windows" && !strings.Contains(string(seen), "HOME=") {
		t.Fatalf("a strict task did not get HOME:\n%s", seen)
	}
}

func TestAJSONTaskIsStrictByDefaultAndAYAMLStepIsLoose(t *testing.T) {
	p := envProjectWith(t, "UNDECLARED_ONE=1")
	if r := cli(t, p.env, "run"); r.code != app.ExitOK {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
	}
	seen, err := os.ReadFile(filepath.Join(p.dir, "seen.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(seen), "UNDECLARED_ONE") || !strings.Contains(string(seen), "PATH=") {
		t.Errorf("a shinsoku.json task without --env-mode is not strict:\n%s", seen)
	}
	y := newCacheProject(t, "version: 1\ngates:\n  check:\n    steps:\n      - id: t\n        run: env | sort > seen.txt\n", nil)
	y.setEnviron(append(slices.Clone(os.Environ()), "UNDECLARED_ONE=1"))
	if r := cli(t, y.env, "run"); r.code != app.ExitOK {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
	}
	if seen, err = os.ReadFile(filepath.Join(y.dir, "seen.txt")); err != nil || !strings.Contains(string(seen), "UNDECLARED_ONE=1") {
		t.Errorf("a shinsoku.yml step is not loose: %v\n%s", err, seen)
	}
}
