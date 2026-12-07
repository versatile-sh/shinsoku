package gotest_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/gate-engine/port"
	"github.com/versatile-sh/gate-engine/splitter/gotest"
)

type fakeRunner map[string]string

func (f fakeRunner) Run(_ context.Context, dir, name string, args ...string) ([]byte, error) {
	out, ok := f[dir+"|"+name+" "+strings.Join(args, " ")]
	if !ok && name == "go" && strings.Join(args, " ") == "env GOFLAGS" {
		return []byte("\n"), nil
	}
	if !ok {
		return nil, errors.New("exit status 1")
	}
	return []byte(out), nil
}

func runner() fakeRunner {
	return fakeRunner{
		"/repo/sub|go list -race ./...": "m/a\nm/b\nm/c\nm/d\nm/e\n",
	}
}

func step(split port.Split) port.Step {
	split.By = gotest.Name
	if split.Options == nil {
		split.Options = map[string][]string{"packages": {"./..."}, "flags": {"-race -count=1 -timeout 75m"}}
	}
	return port.Step{ID: "test", Run: []string{"go test -race -count=1  -timeout 75m ./..."}, Dir: "sub", Split: &split}
}

func rest(list string, exclude ...string) string {
	return restCmd(list, list+" -count=1"+timeout(list), exclude...)
}

func restCmd(listFlags, testFlags string, exclude ...string) string {
	filter := "gate_rest=$gate_list"
	if len(exclude) > 0 {
		filter = "gate_rest=$(printf '%s\\n' \"$gate_list\" | grep -vxF -f /dev/fd/3 3<<'GATE_EXCLUDE'\n" + strings.Join(exclude, "\n") + "\nGATE_EXCLUDE\n)"
	}
	return "gate_list=$(go list " + listFlags + " ./...) || exit $?\n" + filter + "\nif [ -n \"$gate_rest\" ]; then go test -json " + testFlags + ` $gate_rest > "$GATE_RESULTS"; else : > "$GATE_RESULTS"; fi`
}

func timeout(list string) string {
	if list == "-race" {
		return " -timeout 75m"
	}
	return ""
}

func commands(p port.SplitPlan) []string {
	var out []string
	for _, s := range p.Shards {
		out = append(out, s.Run...)
	}
	return out
}

func TestWholeIsRunWithItsStreamCaptured(t *testing.T) {
	got, err := gotest.Splitter{}.Whole(step(port.Split{Target: time.Minute}))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{`go test -json -race -count=1 -timeout 75m ./... > "$GATE_RESULTS"`}; !slices.Equal(got, want) {
		t.Fatalf("whole = %q, want %q", got, want)
	}
}

func TestOptionsAreCheckedAgainstRun(t *testing.T) {
	cases := map[string]struct {
		edit func(*port.Step)
		want string
	}{
		"run differs":     {func(s *port.Step) { s.Run = []string{"go test ./..."} }, "fix: set run: go test -race -count=1 -timeout 75m ./..."},
		"reserved flag":   {func(s *port.Step) { s.Split.Options["flags"] = []string{"-run=TestX"} }, "the flag -run=TestX"},
		"json flag":       {func(s *port.Step) { s.Split.Options["flags"] = []string{"-json"} }, "the flag -json"},
		"unknown option":  {func(s *port.Step) { s.Split.Options["tags"] = []string{"x"} }, `unknown gotest option "tags"`},
		"empty packages":  {func(s *port.Step) { s.Split.Options["packages"] = nil }, "empty packages list"},
		"two run entries": {func(s *port.Step) { s.Run = append(s.Run, "true") }, "does not match its split options"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := step(port.Split{Target: time.Minute})
			c.edit(&s)
			_, err := gotest.Splitter{}.Whole(s)
			if !errors.Is(err, port.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
}

func TestPlanWithoutTimesSpreadsEvenlyAndSaysUnbalanced(t *testing.T) {
	p, err := gotest.Splitter{Runner: runner()}.Plan(t.Context(), port.SplitRequest{Step: step(port.Split{Target: 2 * time.Minute}), Root: "/repo", Fallback: 3})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`go test -json -race -count=1 -timeout 75m m/a m/d > "$GATE_RESULTS"`,
		`go test -json -race -count=1 -timeout 75m m/b m/e > "$GATE_RESULTS"`,
		`go test -json -race -count=1 -timeout 75m m/c > "$GATE_RESULTS"`,
		rest("-race", "m/a", "m/b", "m/c", "m/d", "m/e"),
	}
	if got := commands(p); !slices.Equal(got, want) {
		t.Fatalf("commands =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if p.Balanced || !strings.Contains(p.Note, "no recorded times yet") {
		t.Fatalf("plan %+v must say it is unbalanced", p)
	}
}

func TestPlanUsesRecordedTimes(t *testing.T) {
	times := map[string]time.Duration{"m/a": 100 * time.Second, "m/b": 60 * time.Second, "m/c": 50 * time.Second, "m/d": 40 * time.Second, "m/e": 30 * time.Second}
	req := port.SplitRequest{Step: step(port.Split{Target: 2 * time.Minute}), Root: "/repo", Times: times, Fallback: 8}
	p, err := gotest.Splitter{Runner: runner()}.Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Balanced || len(p.Shards) != 4 {
		t.Fatalf("plan %+v, want 3 balanced shards for 280s at a 120s target and the remainder shard", p)
	}
	var estimates []time.Duration
	for _, s := range p.Shards {
		estimates = append(estimates, s.Estimate)
	}
	if want := []time.Duration{100 * time.Second, 90 * time.Second, 90 * time.Second, 0}; !slices.Equal(estimates, want) {
		t.Fatalf("estimates %v, want %v", estimates, want)
	}
	again, err := gotest.Splitter{Runner: runner()}.Plan(t.Context(), req)
	if err != nil || !reflect.DeepEqual(p, again) {
		t.Fatalf("the same times gave another plan: %+v vs %+v (%v)", p, again, err)
	}
}

func TestStaleTimesCountAsNone(t *testing.T) {
	req := port.SplitRequest{Step: step(port.Split{Target: 2 * time.Minute}), Root: "/repo", Times: map[string]time.Duration{"m/gone": time.Hour}, Fallback: 2}
	p, err := gotest.Splitter{Runner: runner()}.Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if p.Balanced || len(p.Shards) != 3 {
		t.Fatalf("plan %+v, want 2 unbalanced shards and the remainder shard when no listed package has a time", p)
	}
}

func TestBuildFlagsReachTheListing(t *testing.T) {
	s := step(port.Split{Target: time.Hour})
	s.Split.Options["flags"] = []string{"-tags integration -race -count=1 -mod=mod"}
	s.Split.Options["tests"] = []string{"true"}
	s.Run = []string{"go test -tags integration -race -count=1 -mod=mod ./..."}
	tagged := fakeRunner{
		"/repo/sub|go list -tags integration -race -mod=mod ./...":                               "m/a\nm/tagged\n",
		"/repo/sub|go test -tags integration -race -mod=mod -list ^Test|^Fuzz|^Example m/tagged": "TestOnlyTagged\nTestTagged\n",
	}
	req := port.SplitRequest{Step: s, Root: "/repo", Times: map[string]time.Duration{"m/a": time.Second, "m/tagged": 3 * time.Hour, "m/tagged TestOnlyTagged": 2 * time.Hour, "m/tagged TestTagged": time.Hour}}
	p, err := gotest.Splitter{Runner: tagged}.Verify(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`go test -json -tags integration -race -count=1 -mod=mod -run '^(TestOnlyTagged)$' m/tagged > "$GATE_RESULTS"`,
		`go test -json -tags integration -race -count=1 -mod=mod -run '^(TestTagged)$' m/tagged > "$GATE_RESULTS"`,
		`go test -json -tags integration -race -count=1 -mod=mod m/a > "$GATE_RESULTS"`,
		`go test -json -tags integration -race -count=1 -mod=mod -skip '^(TestOnlyTagged|TestTagged)$' m/tagged > "$GATE_RESULTS"`,
		restCmd("-tags integration -race -mod=mod", "-tags integration -race -count=1 -mod=mod", "m/a", "m/tagged"),
	}
	if got := commands(p); !slices.Equal(got, want) {
		t.Fatalf("commands =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestVerifyFailsWhenListingFails(t *testing.T) {
	_, err := gotest.Splitter{Runner: fakeRunner{}}.Verify(t.Context(), port.SplitRequest{Step: step(port.Split{Shards: 2}), Root: "/repo"})
	if err == nil || !strings.Contains(err.Error(), "go list") {
		t.Fatalf("err = %v", err)
	}
}

func TestVerifyPassesForAPlanItMade(t *testing.T) {
	p, err := gotest.Splitter{Runner: runner()}.Verify(t.Context(), port.SplitRequest{Step: step(port.Split{Shards: 2}), Root: "/repo"})
	if err != nil || len(p.Shards) != 3 {
		t.Fatalf("plan %+v, err %v", p, err)
	}
}

const stream = `{"Action":"start","Package":"m/a"}
{"ImportPath":"m/b [m/b.test]","Action":"build-output","Output":"b_test.go:3:1: syntax error\n"}
{"Action":"run","Package":"m/a","Test":"TestOne"}
{"Action":"output","Package":"m/a","Test":"TestOne","Output":"=== RUN   TestOne\n"}
{"Action":"run","Package":"m/a","Test":"TestOne/sub"}
{"Action":"pass","Package":"m/a","Test":"TestOne/sub","Elapsed":0.5}
{"Action":"pass","Package":"m/a","Test":"TestOne","Elapsed":1.5}
{"Action":"skip","Package":"m/a","Test":"TestTwo","Elapsed":0}
{"Action":"output","Package":"m/a","Output":"ok  \tm/a\t2.000s\n"}
{"Action":"pass","Package":"m/a","Elapsed":2}
not json from a tool
`

func TestReadTurnsTheStreamIntoTextResultsAndTimes(t *testing.T) {
	var log strings.Builder
	got, err := gotest.Splitter{}.Read(strings.NewReader(stream), &log)
	if err != nil {
		t.Fatal(err)
	}
	wantLog := "b_test.go:3:1: syntax error\n=== RUN   TestOne\nok  \tm/a\t2.000s\nnot json from a tool\n"
	if log.String() != wantLog {
		t.Fatalf("log = %q, want %q", log.String(), wantLog)
	}
	wantTests := []port.TestResult{{Name: "m/a.TestOne/sub", Result: "pass", Package: "m/a"}, {Name: "m/a.TestOne", Result: "pass", Package: "m/a"}, {Name: "m/a.TestTwo", Result: "skip", Package: "m/a"}}
	if !slices.Equal(got.Tests, wantTests) {
		t.Fatalf("tests = %+v", got.Tests)
	}
	wantTimes := map[string]time.Duration{"m/a": 2 * time.Second, "m/a TestOne": 1500 * time.Millisecond}
	if !reflect.DeepEqual(got.Times, wantTimes) {
		t.Fatalf("times = %v, want %v", got.Times, wantTimes)
	}
	if _, err := (gotest.Splitter{}).Read(strings.NewReader(stream), nil); err != nil {
		t.Fatalf("read without a log: %v", err)
	}
}

func TestShardsRunAPackageAddedAfterThePlan(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/m\n\ngo 1.21\n")
	write("a/a_test.go", "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n")
	environ := append(os.Environ(), "GOTOOLCHAIN=local", "GOFLAGS=", "GOWORK=off")
	s := port.Step{ID: "test", Run: []string{"go test -count=1 ./..."}, Split: &port.Split{By: gotest.Name, Shards: 2, Options: map[string][]string{"flags": {"-count=1"}}}}
	p, err := gotest.Splitter{Runner: gotest.CLI{Environ: environ}}.Plan(t.Context(), port.SplitRequest{Step: s, Root: dir})
	if err != nil {
		t.Fatal(err)
	}
	write("z/z_test.go", "package z\n\nimport \"testing\"\n\nfunc TestLate(t *testing.T) {}\n")
	var all strings.Builder
	for i, sh := range p.Shards {
		results := filepath.Join(t.TempDir(), "r.json")
		cmd := exec.CommandContext(t.Context(), "sh", "-c", sh.Run[0])
		cmd.Dir, cmd.Env = dir, append(environ, "GATE_RESULTS="+results)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("shard %d %q: %v\n%s", i, sh.Run[0], err, out)
		}
		data, _ := os.ReadFile(results)
		all.Write(data)
	}
	got, err := gotest.Splitter{}.Read(strings.NewReader(all.String()), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(got.Tests, func(r port.TestResult) bool { return r.Name == "example.com/m/z.TestLate" }) {
		t.Fatalf("tests %+v: a package added after the plan ran in no shard", got.Tests)
	}
}

func TestReadRecordsPackageResultsOfARealGoTestRun(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"go.mod":        "module example.com/pr\n\ngo 1.21\n",
		"tm/tm_test.go": "package tm\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) { m.Run(); os.Exit(3) }\n\nfunc TestA(t *testing.T) {}\n",
		"bf/bf_test.go": "package bf\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) { undefined() }\n",
		"nt/nt.go":      "package nt\n",
		"ok/ok_test.go": "package ok\n\nimport \"testing\"\n\nfunc TestO(t *testing.T) {}\n",
		"pn/pn.go":      "package pn\n\nfunc init() {}\n",
		"pn/pn_test.go": "package pn\n\nimport \"testing\"\n\nfunc init() { panic(\"boom\") }\n\nfunc TestP(t *testing.T) {}\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-count=1", "./...")
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "GOTOOLCHAIN=local", "GOFLAGS=", "GOWORK=off")
	out, _ := cmd.Output()
	got, err := gotest.Splitter{}.Read(strings.NewReader(string(out)), nil)
	if err != nil {
		t.Fatal(err)
	}
	results := map[string]string{}
	for _, p := range got.Packages {
		results[strings.TrimPrefix(p.Name, "example.com/pr/")] = p.Result
	}
	want := map[string]string{"tm": "fail", "bf": "build-failed", "nt": "no-tests", "ok": "pass", "pn": "fail"}
	if !reflect.DeepEqual(results, want) {
		t.Fatalf("package results %v, want %v", results, want)
	}
}

func TestListingErrorsShowTheEndOfStderr(t *testing.T) {
	_, err := gotest.CLI{}.Run(t.Context(), t.TempDir(), "sh", "-c", "x=cau; echo first >&2; echo middle >&2; echo \"real ${x}se\" >&2; exit 3")
	if err == nil || !strings.Contains(err.Error(), "real cause") || !strings.Contains(err.Error(), "first") {
		t.Fatalf("err %v", err)
	}
}

func TestListingRunsWithTheStepEnv(t *testing.T) {
	r := gotest.CLI{Environ: []string{"PATH=" + os.Getenv("PATH"), "GATE_X=base"}}.WithEnv(map[string]string{"GATE_X": "step"})
	out, err := r.Run(t.Context(), t.TempDir(), "sh", "-c", "echo $GATE_X")
	if err != nil || strings.TrimSpace(string(out)) != "step" {
		t.Fatalf("out %q err %v", out, err)
	}
}

func TestCheckFailsOnAMissingOrDoubledUnit(t *testing.T) {
	listed := fakeRunner{
		"/repo/sub|go list -race ./...":                          "m/a\nm/b\n",
		"/repo/sub|go test -race -list ^Test|^Fuzz|^Example m/b": "TestOne\nTestTwo\n",
	}
	req := port.SplitRequest{Step: step(port.Split{Shards: 2}), Root: "/repo"}
	pkg := func(name string) port.TestResult { return port.TestResult{Name: name, Result: "pass", Package: name} }
	test := func(p, name string) port.TestResult {
		return port.TestResult{Name: p + "." + name, Result: "pass", Package: p}
	}
	cases := map[string]struct {
		ran  []port.ShardResults
		want string
	}{
		"complete": {[]port.ShardResults{
			{Packages: []port.TestResult{pkg("m/a")}},
			{Packages: []port.TestResult{pkg("m/b")}, Tests: []port.TestResult{test("m/b", "TestOne"), test("m/b", "TestOne/sub")}},
			{Packages: []port.TestResult{pkg("m/b")}, Tests: []port.TestResult{test("m/b", "TestTwo")}},
		}, ""},
		"a package in no shard": {[]port.ShardResults{{Packages: []port.TestResult{pkg("m/b")}}}, "missing m/a"},
		"a test in no bucket": {[]port.ShardResults{
			{Packages: []port.TestResult{pkg("m/a")}},
			{Packages: []port.TestResult{pkg("m/b")}, Tests: []port.TestResult{test("m/b", "TestOne")}},
			{Packages: []port.TestResult{pkg("m/b")}},
		}, "missing m/b.TestTwo"},
		"a whole package twice": {[]port.ShardResults{
			{Packages: []port.TestResult{pkg("m/a")}},
			{Packages: []port.TestResult{pkg("m/b")}, Tests: []port.TestResult{test("m/b", "TestOne"), test("m/b", "TestTwo")}},
			{Packages: []port.TestResult{pkg("m/b")}, Tests: []port.TestResult{test("m/b", "TestOne"), test("m/b", "TestTwo")}},
		}, "doubled m/b.TestOne, m/b.TestTwo"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := gotest.Splitter{Runner: listed}.Check(t.Context(), req, c.ran)
			if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
				t.Fatalf("err %v, want %q", err, c.want)
			}
		})
	}
}

func TestCommandTemplateShapesTheWholeAndTheShards(t *testing.T) {
	s := step(port.Split{Shards: 2})
	s.Split.Options = map[string][]string{"flags": {"-count=1"}, "command": {".bin/vxtest --all {packages} -- {flags}"}}
	s.Run = []string{".bin/vxtest --all ./... -- -count=1"}
	whole, err := gotest.Splitter{}.Whole(s)
	if err != nil || whole[0] != `.bin/vxtest --all ./... -- -json -count=1 > "$GATE_RESULTS"` {
		t.Fatalf("whole %q err %v", whole, err)
	}
	r := fakeRunner{"/repo/sub|go list ./...": "m/a\nm/b\n"}
	p, err := gotest.Splitter{Runner: r}.Plan(t.Context(), port.SplitRequest{Step: s, Root: "/repo", Fallback: 2})
	if err != nil || p.Shards[0].Run[0] != `.bin/vxtest --all m/a -- -json -count=1 > "$GATE_RESULTS"` {
		t.Fatalf("plan %+v err %v", p, err)
	}
}

func TestFlagsASplitCannotHonourAreRefusedInEverySpelling(t *testing.T) {
	cases := map[string]func(*port.Step){
		"-test.run=TestOK":       func(s *port.Step) { s.Split.Options["flags"] = []string{"-count=1 -test.run=TestOK"} },
		"-test.failfast":         func(s *port.Step) { s.Split.Options["flags"] = []string{"-count=1 -test.failfast"} },
		"--bench=.":              func(s *port.Step) { s.Split.Options["flags"] = []string{"-count=1 --bench=."} },
		"-coverprofile=c.out":    func(s *port.Step) { s.Split.Options["flags"] = []string{"-count=1 -coverprofile=c.out"} },
		"-test.cpuprofile=c":     func(s *port.Step) { s.Split.Options["flags"] = []string{"-count=1 -test.cpuprofile=c"} },
		"-memprofile=m":          func(s *port.Step) { s.Split.Options["flags"] = []string{"-count=1 -memprofile=m"} },
		"-blockprofile=b":        func(s *port.Step) { s.Split.Options["flags"] = []string{"-count=1 -blockprofile=b"} },
		"-mutexprofile=m":        func(s *port.Step) { s.Split.Options["flags"] = []string{"-count=1 -mutexprofile=m"} },
		"-trace=t":               func(s *port.Step) { s.Split.Options["flags"] = []string{"-count=1 -trace=t"} },
		"-outputdir=d":           func(s *port.Step) { s.Split.Options["flags"] = []string{"-count=1 -outputdir=d"} },
		"-o=bin":                 func(s *port.Step) { s.Split.Options["flags"] = []string{"-count=1 -o=bin"} },
		"-run in the command":    func(s *port.Step) { s.Split.Options["command"] = []string{"go test -run X {flags} {packages}"} },
		"-run=TestOK in GOFLAGS": func(s *port.Step) { s.Env = map[string]string{"GOFLAGS": "-run=TestOK"} },
	}
	for want, edit := range cases {
		t.Run(want, func(t *testing.T) {
			s := step(port.Split{Target: time.Minute})
			s.Split.Options["flags"] = []string{"-count=1"}
			edit(&s)
			o := s.Split.Options
			flags := strings.Join(o["flags"], " ")
			template := gotest.DefaultCommand
			if c, ok := o["command"]; ok {
				template = c[0]
			}
			s.Run = []string{strings.Join(strings.Fields(strings.NewReplacer("{flags}", flags, "{packages}", "./...").Replace(template)), " ")}
			_, err := gotest.Splitter{}.Whole(s)
			if !errors.Is(err, port.ErrInvalid) || !strings.Contains(err.Error(), strings.Fields(want)[0]) {
				t.Fatalf("err = %v, want a refusal naming %s", err, want)
			}
		})
	}
}

func TestValidateRefusesTheEffectiveGOFLAGS(t *testing.T) {
	s := step(port.Split{Shards: 2})
	r := runner()
	r["/repo/sub|go env GOFLAGS"] = "-mod=mod -test.run=TestOK\n"
	err := gotest.Splitter{Runner: r}.Validate(t.Context(), port.SplitRequest{Step: s, Root: "/repo"})
	if !errors.Is(err, port.ErrInvalid) || !strings.Contains(err.Error(), "-test.run=TestOK in the effective GOFLAGS") {
		t.Fatalf("err = %v", err)
	}
	if _, err := (gotest.Splitter{Runner: r}).Plan(t.Context(), port.SplitRequest{Step: s, Root: "/repo"}); !errors.Is(err, port.ErrInvalid) {
		t.Fatalf("plan err = %v", err)
	}
}

func TestPlanNamesPackagesNeverMeasuredAndPerShardTimeouts(t *testing.T) {
	s := step(port.Split{Target: time.Minute})
	p, err := gotest.Splitter{Runner: runner()}.Plan(t.Context(), port.SplitRequest{Step: s, Root: "/repo", Times: map[string]time.Duration{"m/a": time.Second}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"4 packages never measured, so estimated: m/b, m/c, m/d, m/e", "-timeout and timeout: apply to each shard"} {
		if !strings.Contains(p.Note, want) {
			t.Fatalf("note %q, want %q", p.Note, want)
		}
	}
}

func TestCheckFollowsEveryTestOfACutPackage(t *testing.T) {
	listed := fakeRunner{
		"/repo/sub|go list -race ./...":                          "m/a\nm/b\n",
		"/repo/sub|go test -race -list ^Test|^Fuzz|^Example m/b": "TestOne\nTestTwo\n",
	}
	ran := []port.ShardResults{
		{Packages: []port.TestResult{{Name: "m/a", Result: "pass", Package: "m/a"}}},
		{Packages: []port.TestResult{{Name: "m/b", Result: "pass", Package: "m/b"}}, Tests: []port.TestResult{{Name: "m/b.TestOne", Result: "pass", Package: "m/b"}}},
	}
	req := port.SplitRequest{Step: step(port.Split{Shards: 2}), Root: "/repo"}
	if err := (gotest.Splitter{Runner: listed}).Check(t.Context(), req, ran); err != nil {
		t.Fatalf("a package run whole in one shard needs no test check: %v", err)
	}
	req.Cut = []string{"m/b"}
	if err := (gotest.Splitter{Runner: listed}).Check(t.Context(), req, ran); err == nil || !strings.Contains(err.Error(), "missing m/b.TestTwo") {
		t.Fatalf("err = %v, want TestTwo missing from the cut package", err)
	}
}

func TestTheRemainderShardFailsWhenItCannotList(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte("#!/bin/sh\nif [ \"$1\" = list ]; then echo broken >&2; exit 3; fi\necho ran >&2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := gotest.Splitter{Runner: runner()}.Plan(t.Context(), port.SplitRequest{Step: step(port.Split{Shards: 2}), Root: "/repo"})
	if err != nil {
		t.Fatal(err)
	}
	last := p.Shards[len(p.Shards)-1].Run[0]
	cmd := exec.CommandContext(t.Context(), "sh", "-c", last)
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "GATE_RESULTS="+filepath.Join(bin, "r.json"))
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 || strings.Contains(string(out), "ran") {
		t.Fatalf("remainder shard: %v\n%s", err, out)
	}
}
