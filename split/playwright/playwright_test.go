package playwright_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/balance"
	"github.com/versatile-sh/shinsoku/split/playwright"
)

const (
	sep = " › "

	alphaAdds       = "alpha" + sep + "a.spec.ts:2" + sep + "adds"
	betaAdds        = "beta" + sep + "a.spec.ts:2" + sep + "adds"
	alphaMultiplies = "alpha" + sep + "a.spec.ts:6" + sep + "math" + sep + "multiplies"
	betaMultiplies  = "beta" + sep + "a.spec.ts:6" + sep + "math" + sep + "multiplies"
	alphaHolds      = "alpha" + sep + "b.spec.ts:2" + sep + "holds"
	betaHolds       = "beta" + sep + "b.spec.ts:4" + sep + "holds"
)

func TestIDShape(t *testing.T) {
	id, err := playwright.ID("alpha", "a.spec.ts", 6, "math"+sep+"multiplies")
	if err != nil {
		t.Fatal(err)
	}
	if id != alphaMultiplies {
		t.Fatalf("id %q", id)
	}
	if _, err := playwright.ID("a"+sep+"b", "a.spec.ts", 1, "adds"); !errors.Is(err, playwright.ErrInvalidInput) {
		t.Fatalf("separator in project: %v", err)
	}
	if _, err := playwright.ID("alpha", "a.spec.ts", 0, "adds"); !errors.Is(err, playwright.ErrInvalidInput) {
		t.Fatalf("line: %v", err)
	}
}

func TestListReadsRecordedReport(t *testing.T) {
	pw := newTests(t, fixture(t, "list.json"), fixture(t, "help-with.txt"))
	got, err := pw.List(context.Background(), "/repo", []string{"alpha", "beta"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, test := range got {
		ids = append(ids, test.ID)
		if test.File == "" || test.Line < 1 || test.Project == "" || test.Title == "" {
			t.Fatalf("incomplete %+v", test)
		}
	}
	want := []string{alphaAdds, betaAdds, alphaMultiplies, betaMultiplies, alphaHolds, betaHolds}
	if !slices.Equal(ids, want) {
		t.Fatalf("ids %q", ids)
	}
}

func TestPlanPacksFilesAndTests(t *testing.T) {
	pw := newTests(t, fixture(t, "list.json"), fixture(t, "help-with.txt"))
	plan := planOf(t, pw, playwright.LevelFile)
	if !plan.Balanced || plan.Median != 40*time.Millisecond {
		t.Fatalf("balanced %v median %s", plan.Balanced, plan.Median)
	}
	assertShards(t, plan, [][]string{
		{alphaAdds, alphaMultiplies},
		{alphaHolds, betaAdds, betaMultiplies, betaHolds},
	}, []time.Duration{140 * time.Millisecond, 130 * time.Millisecond})

	byTest := planOf(t, pw, playwright.LevelTest)
	assertShards(t, byTest, [][]string{
		{alphaAdds, betaAdds, betaMultiplies},
		{alphaMultiplies, alphaHolds, betaHolds},
	}, []time.Duration{140 * time.Millisecond, 130 * time.Millisecond})
	if slices.Contains(byTest.Shards[0].IDs, alphaMultiplies) {
		t.Fatal("file a stayed together at test level")
	}
}

func TestPlanIsStableWhenTheReportIsReversed(t *testing.T) {
	pw := newTests(t, fixture(t, "list.json"), fixture(t, "help-with.txt"))
	left := planOf(t, pw, playwright.LevelFile)
	reversed := reverseReport(t, []byte(fixture(t, "list.json")))
	pw = newTests(t, string(reversed), fixture(t, "help-with.txt"))
	right := planOf(t, pw, playwright.LevelFile)
	if !slices.Equal(idsOf(left), idsOf(right)) {
		t.Fatalf("left %q right %q", idsOf(left), idsOf(right))
	}
}

func TestPlanSpreadsEqualWeights(t *testing.T) {
	raw := `{
	  "suites": [{
	    "title": "a.spec.ts",
	    "file": "a.spec.ts",
	    "specs": [
	      {"title": "c", "file": "a.spec.ts", "line": 3, "tests": [{"projectName": "p", "results": []}]},
	      {"title": "a", "file": "a.spec.ts", "line": 1, "tests": [{"projectName": "p", "results": []}]},
	      {"title": "b", "file": "a.spec.ts", "line": 2, "tests": [{"projectName": "p", "results": []}]}
	    ]
	  }]
	}`
	pw := newTests(t, raw, fixture(t, "help-with.txt"))
	plan := planOf(t, pw, playwright.LevelTest)
	assertShards(t, plan, [][]string{
		{"p" + sep + "a.spec.ts:1" + sep + "a", "p" + sep + "a.spec.ts:3" + sep + "c"},
		{"p" + sep + "a.spec.ts:2" + sep + "b"},
	}, []time.Duration{0, 0})
}

func TestPlanFallsBackWhenTestListIsAbsent(t *testing.T) {
	pw := newTests(t, fixture(t, "list.json"), fixture(t, "help-without.txt"))
	plan := planOf(t, pw, "")
	if plan.Balanced {
		t.Fatal("balanced without --test-list")
	}
	if len(plan.Shards) != 2 || len(plan.Shards[0].IDs) == 0 {
		t.Fatalf("time plan dropped: %+v", plan.Shards)
	}
	cmd, err := plan.Select(2, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"npx", "playwright", "test", "--shard", "2/2", "--reporter=json", "--project", "alpha", "--project", "beta"}
	if !slices.Equal(cmd, want) {
		t.Fatalf("command %q", cmd)
	}
	onlyInvert := newTests(t, fixture(t, "list.json"), "  --test-list-invert <file>\n")
	if planOf(t, onlyInvert, "").Balanced {
		t.Fatal("--test-list-invert counted as --test-list")
	}
}

func TestSelectWritesTheTestList(t *testing.T) {
	pw := newTests(t, fixture(t, "list.json"), fixture(t, "help-with.txt"))
	plan, err := pw.Plan(context.Background(), playwright.Options{
		Dir: "/repo", Projects: []string{"alpha"}, Count: 2, Level: playwright.LevelFile, Reporters: []string{"line"},
		Times: playwright.Times{alphaAdds: 100 * time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "shard.txt")
	cmd, err := plan.Select(1, path)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != strings.Join(plan.Shards[0].Lines, "\n")+"\n" {
		t.Fatalf("list %q", body)
	}
	for _, line := range plan.Shards[0].Lines {
		if !strings.HasPrefix(line, "[") || strings.Contains(line, ":5 ›") {
			t.Fatalf("line %q", line)
		}
	}
	joined := strings.Join(cmd, " ")
	if !strings.Contains(joined, "--test-list "+path) || !strings.Contains(joined, "--reporter=json,line") {
		t.Fatalf("command %q", cmd)
	}
	if _, err := plan.Select(9, path); !errors.Is(err, playwright.ErrInvalidInput) {
		t.Fatalf("missing shard: %v", err)
	}
}

func TestPlanRejectsBadOptions(t *testing.T) {
	pw := newTests(t, fixture(t, "list.json"), fixture(t, "help-with.txt"))
	_, err := pw.Plan(context.Background(), playwright.Options{Dir: "/repo", Count: 0})
	if !errors.Is(err, playwright.ErrInvalidInput) {
		t.Fatalf("count: %v", err)
	}
	_, err = pw.Plan(context.Background(), playwright.Options{Dir: "/repo", Count: 1, Level: "suite"})
	if !errors.Is(err, playwright.ErrInvalidInput) {
		t.Fatalf("level: %v", err)
	}
	_, err = pw.Plan(context.Background(), playwright.Options{
		Dir: "/repo", Count: 1, Times: playwright.Times{alphaAdds: -time.Millisecond},
	})
	if !errors.Is(err, playwright.ErrInvalidInput) {
		t.Fatalf("negative: %v", err)
	}
	_, err = pw.Plan(context.Background(), playwright.Options{Dir: "/repo", Count: 1, Reporters: []string{"a,b"}})
	if !errors.Is(err, playwright.ErrInvalidInput) {
		t.Fatalf("reporter: %v", err)
	}
	if _, err := playwright.New(nil); !errors.Is(err, playwright.ErrInvalidInput) {
		t.Fatalf("nil runner: %v", err)
	}
}

func TestCheckRecordedShards(t *testing.T) {
	planned := []string{alphaAdds, betaAdds, alphaMultiplies, betaMultiplies, alphaHolds, betaHolds}
	one := []byte(fixture(t, "shard-1.json"))
	two := []byte(fixture(t, "shard-2.json"))
	if err := playwright.Check(planned, [][]byte{one, two}); err != nil {
		t.Fatal(err)
	}
	err := playwright.Check(planned, [][]byte{one})
	if !errors.Is(err, balance.ErrIncomplete) || !strings.Contains(err.Error(), "missing ") || !strings.Contains(err.Error(), betaAdds) {
		t.Fatalf("missing: %v", err)
	}
	err = playwright.Check(planned, [][]byte{one, two, one})
	if !errors.Is(err, playwright.ErrIncomplete) || !strings.Contains(err.Error(), "doubled "+alphaAdds) {
		t.Fatalf("doubled: %v", err)
	}
	extra := bytes.ReplaceAll(two, []byte(`"holds"`), []byte(`"other"`))
	err = playwright.Check(planned, [][]byte{one, extra})
	if err == nil || !strings.Contains(err.Error(), "unexpected ") || !strings.Contains(err.Error(), "missing ") {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestReadTimesUsesTheFinalAttempt(t *testing.T) {
	got, err := playwright.ReadTimes([][]byte{
		[]byte(fixture(t, "shard-1.json")),
		[]byte(fixture(t, "shard-2.json")),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]playwright.Timing{
		alphaAdds:       {ID: alphaAdds, Duration: 11 * time.Millisecond},
		alphaMultiplies: {ID: alphaMultiplies, Duration: 8 * time.Millisecond, Retries: 1},
		betaAdds:        {ID: betaAdds, Duration: 10 * time.Millisecond},
		betaMultiplies:  {ID: betaMultiplies, Duration: 30 * time.Millisecond},
		alphaHolds:      {ID: alphaHolds, Duration: 50 * time.Millisecond},
		betaHolds:       {ID: betaHolds, Duration: 4500 * time.Microsecond},
	}
	if len(got) != len(want) {
		t.Fatalf("timings %d", len(got))
	}
	for _, timing := range got {
		if timing != want[timing.ID] {
			t.Fatalf("timing %+v want %+v", timing, want[timing.ID])
		}
	}
	reversed, err := playwright.ReadTimes([][]byte{[]byte(fixture(t, "retry.json"))})
	if err != nil {
		t.Fatal(err)
	}
	if len(reversed) != 1 || reversed[0].Retries != 1 || reversed[0].Duration != 9*time.Millisecond {
		t.Fatalf("reversed %+v", reversed)
	}
	if _, err := playwright.ReadTimes([][]byte{[]byte(fixture(t, "shard-1.json")), []byte(fixture(t, "shard-1.json"))}); err == nil {
		t.Fatal("duplicate timing accepted")
	}
}

func TestListRejectsADuplicateID(t *testing.T) {
	raw := `{
	  "suites": [{
	    "title": "a.spec.ts", "file": "a.spec.ts",
	    "specs": [
	      {"title": "adds", "file": "a.spec.ts", "line": 2, "tests": [{"projectName": "alpha"}]},
	      {"title": "adds", "file": "a.spec.ts", "line": 2, "tests": [{"projectName": "alpha"}]}
	    ]
	  }]
	}`
	pw := newTests(t, raw, fixture(t, "help-with.txt"))
	if _, err := pw.List(context.Background(), "/repo", nil); !errors.Is(err, playwright.ErrInvalidInput) {
		t.Fatalf("duplicate: %v", err)
	}
}

type fakeRunner struct {
	list string
	help string
}

func (f fakeRunner) Run(_ context.Context, dir, name string, args ...string) ([]byte, error) {
	if dir != "/repo" || name != "npx" {
		return nil, errors.New("unexpected command")
	}
	if slices.Contains(args, "--help") {
		return []byte(f.help), nil
	}
	if slices.Contains(args, "--list") && slices.Contains(args, "--reporter=json") {
		return []byte(f.list), nil
	}
	return nil, errors.New("unexpected args")
}

func newTests(t *testing.T, list, help string) *playwright.Tests {
	t.Helper()
	pw, err := playwright.New(fakeRunner{list: list, help: help})
	if err != nil {
		t.Fatal(err)
	}
	return pw
}

func planOf(t *testing.T, pw *playwright.Tests, level string) playwright.Plan {
	t.Helper()
	plan, err := pw.Plan(context.Background(), playwright.Options{
		Dir:      "/repo",
		Projects: []string{"alpha", "beta"},
		Count:    2,
		Level:    level,
		Times: playwright.Times{
			alphaAdds:      100 * time.Millisecond,
			betaAdds:       10 * time.Millisecond,
			betaMultiplies: 30 * time.Millisecond,
			alphaHolds:     50 * time.Millisecond,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func assertShards(t *testing.T, plan playwright.Plan, ids [][]string, costs []time.Duration) {
	t.Helper()
	if len(plan.Shards) != len(ids) {
		t.Fatalf("shards %d", len(plan.Shards))
	}
	for i, shard := range plan.Shards {
		if shard.Index != i+1 || shard.Count != len(ids) || !slices.Equal(shard.IDs, ids[i]) || shard.Cost != costs[i] {
			t.Fatalf("shard %d %+v", i, shard)
		}
		if len(shard.Lines) != len(shard.IDs) {
			t.Fatalf("lines %q ids %q", shard.Lines, shard.IDs)
		}
	}
}

func idsOf(plan playwright.Plan) []string {
	var out []string
	for _, shard := range plan.Shards {
		out = append(out, shard.IDs...)
	}
	return out
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func reverseReport(t *testing.T, raw []byte) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	suites, _ := doc["suites"].([]any)
	slices.Reverse(suites)
	for _, suite := range suites {
		obj, _ := suite.(map[string]any)
		specs, _ := obj["specs"].([]any)
		slices.Reverse(specs)
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
