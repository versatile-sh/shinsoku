package jsonfile_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/config/jsonfile"
	"github.com/versatile-sh/shinsoku/port"
)

const realTurbo = `{
  // the diamond
  "$schema": "https://turborepo.dev/schema.json",
  "ui": "stream", /* trailing comma follows */
  "tags": ["a"],
  "remoteCache": {"enabled": false},
  "tasks": {
    "build": {"dependsOn": ["^build"], "outputs": ["dist/**"], "description": "compile",},
    "lint": {},
    "test": {"dependsOn": ["^lint", "lint"], "env": ["CI"],},
  },
}
`

func TestARealTurboJSONLoadsAndNamesTheKeysItIgnores(t *testing.T) {
	cfg, err := jsonfile.Parse("turbo.json", []byte(realTurbo))
	if err != nil {
		t.Fatal(err)
	}
	g := cfg.Gates[0]
	if len(g.Steps) != 3 || !g.Steps[0].Script || !reflect.DeepEqual(g.Steps[0].Outputs, []string{"dist/**"}) || !reflect.DeepEqual(g.Steps[2].Declared, []string{"CI"}) {
		t.Fatalf("steps %+v", g.Steps)
	}
	if g.Steps[0].Description != "compile" {
		t.Errorf("description %q", g.Steps[0].Description)
	}
	want := []string{"turbo.json: key tags"}
	for _, w := range want {
		if !slices.ContainsFunc(cfg.Notices, func(n string) bool { return strings.HasPrefix(n, w) && strings.Contains(n, "is ignored: ") }) {
			t.Errorf("no notice starting %q in %q", w, cfg.Notices)
		}
	}
	if len(cfg.Notices) != len(want) {
		t.Errorf("notices %q", cfg.Notices)
	}
	if cfg.Remote == nil || cfg.Remote.Enabled == nil || *cfg.Remote.Enabled {
		t.Errorf("remoteCache %+v", cfg.Remote)
	}
}

func TestKeysThatChangeBehaviourAreErrorsNotWarnings(t *testing.T) {
	cases := map[string]struct{ file, want string }{
		"pipeline":     {`{"pipeline": {"build": {}}}`, `renamed tasks in Turborepo 2 (fix: rename the key to "tasks")`},
		"futureFlags":  {`{"futureFlags": {"filterUsingTasks": 1}, "tasks": {"b": {}}}`, "futureFlags filterUsingTasks must be true or false"},
		"envMode":      {`{"envMode": "paranoid", "tasks": {"b": {}}}`, `envMode "paranoid" is not loose or strict`},
		"unknown":      {`{"banana": 1, "tasks": {"b": {}}}`, `unknown key "banana"`},
		"task extends": {`{"tasks": {"b": {"extends": false}}}`, `unknown key "extends" in task "b"`},
	}
	for name, c := range cases {
		_, err := jsonfile.Parse("turbo.json", []byte(c.file))
		if !errors.Is(err, port.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

func TestUnknownFutureFlagsWarnByName(t *testing.T) {
	cfg, err := jsonfile.Parse("turbo.json", []byte(`{"futureFlags": {"zeta": true, "alpha": false, "longerSignatureKey": true}, "tasks": {"b": {}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Notices) != 1 || cfg.Notices[0] != "turbo.json: futureFlags alpha, zeta are ignored: shinsoku does not know them" || !cfg.Gates[0].Future.LongerSignatureKey {
		t.Errorf("notices %q, flags %+v", cfg.Notices, cfg.Gates[0].Future)
	}
	if _, err := jsonfile.Parse("turbo.json", []byte(`{"futureFlags": {}, "tasks": {"b": {}}}`)); err != nil {
		t.Fatal(err)
	}
}

func TestCommentsInStringsSurviveAndCommentsElsewhereGo(t *testing.T) {
	file := "{\n  \"tasks\": {\n    \"a\": {\"command\": \"echo // not a comment, /* nor this */\"}, // gone\n    /* gone\n    too */ \"b\": {\"command\": \"x\", \"dependsOn\": [\"a\",],},\n  },\n}\n"
	cfg, err := jsonfile.Parse(jsonfile.Name, []byte(file))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Gates[0].Steps[0].Run[0]; got != "echo // not a comment, /* nor this */" {
		t.Errorf("command %q", got)
	}
	if !reflect.DeepEqual(cfg.Gates[0].Steps[1].Needs, []string{"a"}) {
		t.Errorf("needs %v", cfg.Gates[0].Steps[1].Needs)
	}
}

func TestAnUnclosedCommentAndABOM(t *testing.T) {
	if _, err := jsonfile.Parse(jsonfile.Name, []byte(`{"tasks": {"a": {"command": "x"}}} /* open`)); err == nil || !strings.Contains(err.Error(), "never closed") {
		t.Errorf("error %v", err)
	}
	if _, err := jsonfile.Parse(jsonfile.Name, []byte("\xEF\xBB\xBF"+`{"tasks": {"a": {"command": "x"}}}`)); err != nil {
		t.Errorf("a byte order mark: %v", err)
	}
}

func TestATurboFileIsReadAndNeverWritten(t *testing.T) {
	f := jsonfile.Turbo{Name: "turbo.jsonc"}
	if f.File() != "turbo.jsonc" {
		t.Fatal(f.File())
	}
	if _, err := f.Encode(port.Config{}); !errors.Is(err, port.ErrInvalid) {
		t.Fatal(err)
	}
}

const root = `{"tasks": {
  "build": {"dependsOn": ["^build"], "outputs": ["dist/**"], "cache": true},
  "lint": {"dependsOn": ["build"], "inputs": ["src/**"]},
  "test": {"dependsOn": ["^lint", "lint"]}
}}`

func packageOf(t *testing.T, file string) jsonfile.PackageConfig {
	t.Helper()
	pc, err := jsonfile.PackageTasks([]byte(root), "apps/web/turbo.json", []byte(file))
	if err != nil {
		t.Fatal(err)
	}
	return pc
}

func TestAPackageAppendsWithTheExtendsTokenAndReplacesWithout(t *testing.T) {
	pc := packageOf(t, `{
  // web
  "extends": ["//"],
  "tasks": {
    "build": {"outputs": ["$TURBO_EXTENDS$", ".next/**"], "dependsOn": ["$TURBO_EXTENDS$", "a#lint"]},
    "lint": {"cache": false, "inputs": ["lib/**"]},
  },
}`)
	b, l := pc.Tasks["build"], pc.Tasks["lint"]
	if !reflect.DeepEqual(b.Outputs, []string{"dist/**", ".next/**"}) || !reflect.DeepEqual(b.Needs, []string{"^build", "a#lint"}) || b.NoCache {
		t.Errorf("build %+v", b)
	}
	if !l.NoCache || !reflect.DeepEqual(l.Inputs, []string{"lib/**"}) || !reflect.DeepEqual(l.Needs, []string{"build"}) {
		t.Errorf("lint replaces its inputs and inherits its needs: %+v", l)
	}
	if _, ok := pc.Tasks["test"]; ok || len(pc.Without) != 0 {
		t.Errorf("an untouched task is not in the package: %v %v", pc.Tasks, pc.Without)
	}
}

func TestAPackageMayExcludeDefineANewTaskAndStartOver(t *testing.T) {
	pc := packageOf(t, `{"extends": ["//"], "tasks": {
  "test": {"extends": false},
  "dev": {"persistent": true, "cache": false},
  "lint": {"extends": false, "command": "eslint ."}
}}`)
	if !reflect.DeepEqual(pc.Without, []string{"test"}) {
		t.Errorf("without %v", pc.Without)
	}
	if dev := pc.Tasks["dev"]; !dev.Persistent || !dev.Script {
		t.Errorf("dev %+v", dev)
	}
	if lint := pc.Tasks["lint"]; len(lint.Needs) != 0 || len(lint.Inputs) != 0 || !reflect.DeepEqual(lint.Run, []string{"eslint ."}) {
		t.Errorf("a task that does not inherit starts empty: %+v", lint)
	}
}

func TestAPackageFileRulesFailWithTheFix(t *testing.T) {
	cases := map[string]struct{ file, want string }{
		"no extends":        {`{"tasks": {}}`, `add "extends": ["//"]`},
		"other extends":     {`{"extends": ["//", "ui"]}`, `extends only the root`},
		"root key":          {`{"extends": ["//"], "globalEnv": ["A"]}`, `unknown key "globalEnv"`},
		"package#task":      {`{"extends": ["//"], "tasks": {"ui#build": {}}}`, `fix: write "build"`},
		"token not first":   {`{"extends": ["//"], "tasks": {"build": {"outputs": [".next/**", "$TURBO_EXTENDS$"]}}}`, "must be the first entry"},
		"token in a scalar": {`{"extends": ["//"], "tasks": {"build": {"cache": ["$TURBO_EXTENDS$"]}}}`, "must be the first entry"},
		"bad extends flag":  {`{"extends": ["//"], "tasks": {"build": {"extends": "no"}}}`, "extends must be true or false"},
	}
	for name, c := range cases {
		_, err := jsonfile.PackageTasks([]byte(root), "apps/web/turbo.json", []byte(c.file))
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.HasPrefix(err.Error(), "apps/web/turbo.json: ") {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

func TestAPackageTagsAreReadForBoundariesWithoutANotice(t *testing.T) {
	pc := packageOf(t, `{"extends": ["//"], "tags": ["ui"]}`)
	if len(pc.Notices) != 0 {
		t.Errorf("notices %q", pc.Notices)
	}
	tags, err := jsonfile.PackageTags([]byte(`{"extends": ["//"], "tags": ["ui", "internal"],}`))
	if err != nil || !slices.Equal(tags, []string{"ui", "internal"}) {
		t.Errorf("tags %v, %v", tags, err)
	}
	if _, err := jsonfile.PackageTasks([]byte(`{"tasks":{}}`), "apps/web/turbo.json", []byte(`{"extends": ["//"], "tags": "ui"}`)); err == nil || !strings.Contains(err.Error(), "tags must be a list of strings") {
		t.Errorf("tags as a string: %v", err)
	}
}

func TestBoundariesReadTagRulesAndRefuseAnUnknownKey(t *testing.T) {
	r, err := jsonfile.Boundaries([]byte(`{
  // rules
  "tasks": {},
  "boundaries": {
    "implicitDependencies": ["env"],
    "tags": {
      "public": {"dependencies": {"allow": ["public"], "deny": ["internal", "@repo/x"]}},
      "internal": {"dependents": {"allow": []}},
    },
  },
}`))
	if err != nil {
		t.Fatal(err)
	}
	pub, in := r.Tags["public"], r.Tags["internal"]
	if !slices.Equal(r.Implicit, []string{"env"}) || !pub.Dependencies.HasAllow || !slices.Equal(pub.Dependencies.Deny, []string{"@repo/x", "internal"}) || pub.Dependents.HasAllow {
		t.Errorf("rules %+v", r)
	}
	if !in.Dependents.HasAllow || len(in.Dependents.Allow) != 0 {
		t.Errorf("an empty allow list allows nothing: %+v", in)
	}
	for _, bad := range []string{
		`{"tasks": {}, "boundaries": {"tag": {}}}`,
		`{"tasks": {}, "boundaries": {"tags": {"x": {"dependencies": {"only": []}}}}}`,
		`{"tasks": {}, "boundaries": {"tags": {"x": {"dependents": {"deny": "y"}}}}}`,
	} {
		if _, err := jsonfile.Boundaries([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
		if _, err := jsonfile.Parse("turbo.json", []byte(bad)); err == nil {
			t.Errorf("run would load %s", bad)
		}
	}
}

func TestTheConcurrencyKeyIsReadAsTextOrANumber(t *testing.T) {
	for file, want := range map[string]string{
		`{"concurrency": "50%", "tasks": {"b": {}}}`: "50%",
		`{"concurrency": 4, "tasks": {"b": {}}}`:     "4",
	} {
		cfg, err := jsonfile.Parse("turbo.json", []byte(file))
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.Gates[0].Concurrency; got != want || len(cfg.Notices) != 0 {
			t.Errorf("%s: concurrency %q notices %q, want %q", file, got, cfg.Notices, want)
		}
	}
	if _, err := jsonfile.Parse("turbo.json", []byte(`{"concurrency": true, "tasks": {"b": {}}}`)); !errors.Is(err, port.ErrInvalid) || !strings.Contains(err.Error(), "concurrency must be") {
		t.Errorf("a boolean concurrency: %v", err)
	}
}

func TestJitInputsParseAndBadShapesNameTheFix(t *testing.T) {
	cfg, err := jsonfile.Parse("turbo.json", []byte(`{"tasks": {"b": {"inputs": ["$TURBO_DEFAULT$", "!gen/**", {"mode": "jit", "globs": ["gen/**"]}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	s := cfg.Gates[0].Steps[0]
	if !reflect.DeepEqual(s.Inputs, []string{"$TURBO_DEFAULT$", "!gen/**"}) || !reflect.DeepEqual(s.Deferred, []port.DeferredInput{{Mode: port.DeferJIT, Globs: []string{"gen/**"}}}) {
		t.Fatalf("inputs %q deferred %+v", s.Inputs, s.Deferred)
	}
	for file, want := range map[string]string{
		`{"tasks": {"b": {"inputs": [{"mode": "later", "globs": ["a"]}]}}}`:                           `mode "later" is not "jit" or "dependencyOutputs"`,
		`{"tasks": {"b": {"inputs": [{"mode": "jit", "globs": ["a"], "from": ["^b"]}]}}}`:             "from is only valid with mode dependencyOutputs",
		`{"tasks": {"b": {"inputs": [{"mode": "jit", "globs": []}]}}}`:                                "globs is empty",
		`{"tasks": {"b": {"inputs": [{"mode": "jit", "glob": ["a"]}]}}}`:                              `unknown key "glob"`,
		`{"tasks": {"b": {"inputs": [3]}}}`:                                                           "an entry is a glob or an object",
		`{"tasks": {"b": {"inputs": [{"mode": "dependencyOutputs", "globs": ["a"], "from": []}]}}}`:   "from is empty",
		`{"tasks": {"b": {"inputs": [{"mode": "dependencyOutputs", "globs": ["a"], "from": [""]}]}}}`: "from is empty",
		`{"tasks": {"b": {"inputs": [{"mode": "dependencyOutputs", "globs": ["a"], "from": "^b"}]}}}`: "from",
	} {
		if _, err := jsonfile.Parse("turbo.json", []byte(file)); !errors.Is(err, port.ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", file, err, want)
		}
	}
}

func TestDependencyOutputsInputsParseAndEncodeBack(t *testing.T) {
	file := `{"tasks": {"b": {"command": "true", "inputs": [{"mode": "dependencyOutputs", "globs": ["dist/**/*.d.ts"], "from": ["^build"]}, {"mode": "dependencyOutputs", "globs": ["x"]}]}}}`
	cfg, err := jsonfile.Parse(jsonfile.Name, []byte(file))
	if err != nil {
		t.Fatal(err)
	}
	want := []port.DeferredInput{
		{Mode: port.DeferDependencyOutputs, Globs: []string{"dist/**/*.d.ts"}, From: []string{"^build"}},
		{Mode: port.DeferDependencyOutputs, Globs: []string{"x"}},
	}
	if got := cfg.Gates[0].Steps[0].Deferred; !reflect.DeepEqual(got, want) {
		t.Fatalf("deferred %+v, want %+v", got, want)
	}
	data, err := jsonfile.Encode(cfg)
	if err != nil {
		t.Fatal(err)
	}
	again, err := jsonfile.Parse(jsonfile.Name, data)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	if got := again.Gates[0].Steps[0].Deferred; !reflect.DeepEqual(got, want) {
		t.Fatalf("encoded back as %+v:\n%s", got, data)
	}
}

func TestAPackageTaskInheritsReplacesClearsAndExtendsItsTags(t *testing.T) {
	rootTags := `{"tasks": {"a": {"tags": ["check"]}, "b": {"tags": ["check"]}, "c": {"tags": ["check"]}, "d": {"tags": ["check"]}}}`
	pc, err := jsonfile.PackageTasks([]byte(rootTags), "apps/web/turbo.json", []byte(`{"extends": ["//"], "tasks": {
  "a": {"cache": false},
  "b": {"tags": ["slow"]},
  "c": {"tags": []},
  "d": {"tags": ["$TURBO_EXTENDS$", "slow"]}
}}`))
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string][]string{"a": {"check"}, "b": {"slow"}, "c": {}, "d": {"check", "slow"}} {
		if got := pc.Tasks[id].Tags; !slices.Equal(got, want) {
			t.Errorf("%s tags %q, want %q", id, got, want)
		}
	}
}
