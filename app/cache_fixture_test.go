package app_test

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/schema"
)

const fixtureGateYML = `version: 1
gates:
  check:
    cache: {agreements: 1}
    steps:
      - id: test
        run: go test -count=1 ./...
        split: {by: gotest, target: 2m, flags: "-count=1"}
`

const fixtureTest = `package reader

import (
	"os"
	"testing"
)

func TestFixtureSaysOK(t *testing.T) {
	data, err := os.ReadFile(%q)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "ok\n" {
		t.Fatalf("fixture says %q", data)
	}
}
`

func shardStatuses(r runJSON) map[string]string {
	out := map[string]string{}
	for _, s := range r.Steps {
		if s.SplitOf == "test" && s.Cache != nil && len(s.Run) > 0 && strings.HasPrefix(s.Run[0], "go test ") && slices.Contains(strings.Fields(s.Run[0]), "example.com/fixture/reader") {
			out[s.ID] = s.Cache.Decision + "/" + string(s.Status)
		}
	}
	return out
}

func TestACachedPassIsNotServedAfterAFileTheTestsReadChanges(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatalf("this test runs the go tool, which is not on PATH: %v", err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, c := range []struct {
		name    string
		fixture string
		opened  string
	}{
		{"fixture outside the package", "_fixture/x.txt", "../_fixture/x.txt"},
		{"testdata of the package", "reader/testdata/x.txt", "testdata/x.txt"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, map[string]string{
				"shinsoku.yml":          fixtureGateYML,
				"go.mod":                "module example.com/fixture\n\ngo 1.21\n",
				".gitignore":            ".shinsoku/\n",
				"NOTES.md":              "notes\n",
				c.fixture:               "ok\n",
				"reader/reader.go":      "package reader\n",
				"reader/reader_test.go": strings.Replace(fixtureTest, "%q", `"`+c.opened+`"`, 1),
			})
			git(t, dir, "init", "-q", "-b", "main")
			commitChange(t, dir, "init")
			env := newEnv(t, dir, "GOTOOLCHAIN=local", "GOFLAGS=", "GOWORK=off")
			run := func(step string) (result, runJSON) {
				t.Helper()
				r := cli(t, env, "run", "--json")
				rep := runReport(t, r)
				if len(shardStatuses(rep)) == 0 {
					t.Fatalf("%s: no shard has a cache decision\n%s", step, r.stderr)
				}
				return r, rep
			}

			if r, rep := run("first"); r.code != app.ExitOK || rep.Cache == nil || rep.Cache.Stored == 0 {
				t.Fatalf("first run: %d %+v\n%s", r.code, rep.Cache, r.stderr)
			}
			writeFiles(t, dir, map[string]string{"NOTES.md": "notes, edited\n"})
			commitChange(t, dir, "notes")
			r, rep := run("second")
			for id, d := range shardStatuses(rep) {
				if r.code != app.ExitOK || d != "shadow/passed" {
					t.Fatalf("second run: %d, %s is %s, want a shadow hit that ran and agreed\n%s", r.code, id, d, r.stderr)
				}
			}
			r, rep = run("unchanged")
			for id, d := range shardStatuses(rep) {
				if r.code != app.ExitOK || d != "served/cached" {
					t.Fatalf("unchanged rerun: %d, %s is %s, want it served\n%s", r.code, id, d, r.stderr)
				}
			}

			writeFiles(t, dir, map[string]string{c.fixture: "changed\n"})
			commitChange(t, dir, "edit the fixture")
			r, rep = run("after the fixture edit")
			if r.code == app.ExitOK || rep.Status != schema.StatusFailed {
				t.Fatalf("after the fixture edit: exit %d, status %s, want the tests to run and fail %v\n%s", r.code, rep.Status, shardStatuses(rep), r.stderr)
			}
			for id, d := range shardStatuses(rep) {
				if strings.HasPrefix(d, schema.CacheServed) || !strings.HasSuffix(d, string(schema.StatusFailed)) {
					t.Fatalf("after the fixture edit: %s is %s, want it run and failed", id, d)
				}
			}
		})
	}
}
