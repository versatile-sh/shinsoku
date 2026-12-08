package app

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/port"
)

func TestRunFlagsMapToOneSpec(t *testing.T) {
	const cpus = 8
	base := runOptions{jobs: 4, cpus: cpus, outputLogs: logsFull, executor: "local"}
	with := func(edit func(*runOptions)) runOptions {
		o := base
		edit(&o)
		return o
	}
	cases := map[string]struct {
		args []string
		want runOptions
	}{
		"no flags":                 {nil, base},
		"tasks":                    {[]string{"lint", "test"}, with(func(o *runOptions) { o.tasks = []string{"lint", "test"} })},
		"filter repeats":           {[]string{"--filter=./core/...", "--filter", "example.com/m/x"}, with(func(o *runOptions) { o.filters = []string{"./core/...", "example.com/m/x"} })},
		"affected":                 {[]string{"--affected"}, with(func(o *runOptions) { o.affected = true })},
		"affected with base":       {[]string{"--affected", "--base", "origin/main"}, with(func(o *runOptions) { o.affected, o.base = true, "origin/main" })},
		"since is affected + base": {[]string{"--since", "main"}, with(func(o *runOptions) { o.affected, o.base = true, "main" })},
		"dry":                      {[]string{"--dry"}, with(func(o *runOptions) { o.dry = "text" })},
		"dry-run":                  {[]string{"--dry-run"}, with(func(o *runOptions) { o.dry = "text" })},
		"dry=json":                 {[]string{"--dry=json"}, with(func(o *runOptions) { o.dry = "json" })},
		"dry with --json":          {[]string{"--dry", "--json"}, with(func(o *runOptions) { o.dry, o.asJSON = "json", true })},
		"force":                    {[]string{"--force"}, with(func(o *runOptions) { o.force = true })},
		"force-selection":          {[]string{"--affected", "--force-selection"}, with(func(o *runOptions) { o.affected, o.forceSelection = true, true })},
		"concurrency":              {[]string{"--concurrency", "3"}, with(func(o *runOptions) { o.jobs = 3 })},
		"concurrency percent":      {[]string{"--concurrency=25%"}, with(func(o *runOptions) { o.jobs = 2 })},
		"concurrency 1":            {[]string{"--concurrency", "1"}, with(func(o *runOptions) { o.jobs = 1 })},
		"jobs alias":               {[]string{"--jobs", "6"}, with(func(o *runOptions) { o.jobs = 6 })},
		"cpus":                     {[]string{"--cpus", "3.5"}, with(func(o *runOptions) { o.cpus = 3.5 })},
		"cpus 0 is no limit":       {[]string{"--cpus=0"}, with(func(o *runOptions) { o.cpus = 0 })},
		"mem megabytes":            {[]string{"--mem", "512M"}, with(func(o *runOptions) { o.memKiB = 512 << 10 })},
		"mem gibibytes":            {[]string{"--mem=2GiB"}, with(func(o *runOptions) { o.memKiB = 2 << 20 })},
		"mem bytes":                {[]string{"--mem", "4096"}, with(func(o *runOptions) { o.memKiB = 4 })},
		"serial":                   {[]string{"--serial"}, with(func(o *runOptions) { o.serial = true })},
		"continue":                 {[]string{"--continue"}, base},
		"continue=true":            {[]string{"--continue=true"}, base},
		"continue=deps":            {[]string{"--continue=dependencies-successful"}, base},
		"continue=false":           {[]string{"--continue=false"}, with(func(o *runOptions) { o.failFast = true })},
		"continue=never":           {[]string{"--continue=never"}, with(func(o *runOptions) { o.failFast = true })},
		"fail-fast alias":          {[]string{"--fail-fast"}, with(func(o *runOptions) { o.failFast = true })},
		"only":                     {[]string{"--only", "test"}, with(func(o *runOptions) { o.only, o.tasks = true, []string{"test"} })},
		"output-logs":              {[]string{"--output-logs=errors-only"}, with(func(o *runOptions) { o.outputLogs = logsErrorsOnly })},
		"output-logs none":         {[]string{"--output-logs", "none"}, with(func(o *runOptions) { o.outputLogs = logsNone })},
		"summarize":                {[]string{"--summarize"}, with(func(o *runOptions) { o.summarize = true })},
		"cwd":                      {[]string{"--cwd", "sub"}, with(func(o *runOptions) { o.cwd = "sub" })},
		"gate":                     {[]string{"--gate", "ci"}, with(func(o *runOptions) { o.gate = "ci" })},
		"kept flags": {[]string{"--label", "x", "--allow-dirty", "--keep-tmp", "--json", "--executor", "e"}, with(func(o *runOptions) {
			o.label, o.allowDirty, o.keepTmp, o.asJSON, o.executor = "x", true, true, true, "e"
		})},
		"flags after tasks": {[]string{"test", "--affected"}, with(func(o *runOptions) { o.tasks, o.affected = []string{"test"}, true })},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := parseRun(c.args, cpus)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got  %+v\nwant %+v", got, c.want)
			}
		})
	}
}

func TestRunFlagsThatCannotGoTogetherAreUsageErrors(t *testing.T) {
	cases := map[string]struct {
		args []string
		want string
	}{
		"force-selection alone": {[]string{"--force-selection"}, "--force-selection needs --affected"},
		"base alone":            {[]string{"--base", "main"}, "--base needs --affected"},
		"serial and affected":   {[]string{"--serial", "--affected"}, "takes no --affected"},
		"serial and filter":     {[]string{"--serial", "--filter", "./..."}, "takes no --filter"},
		"only without tasks":    {[]string{"--only"}, "name at least one task"},
		"bad output-logs":       {[]string{"--output-logs", "some"}, `--output-logs "some"`},
		"bad concurrency":       {[]string{"--concurrency", "0"}, `--concurrency "0"`},
		"bad percent":           {[]string{"--concurrency", "x%"}, "a percentage must be above 0"},
		"bad cpus":              {[]string{"--cpus", "-1"}, `--cpus "-1"`},
		"bad mem":               {[]string{"--mem", "lots"}, `--mem "lots"`},
		"zero mem":              {[]string{"--mem", "0"}, `--mem "0"`},
		"continue=always":       {[]string{"--continue=always"}, "never does"},
		"bad dry":               {[]string{"--dry=yaml"}, "--dry takes text or json"},
		"unknown flag":          {[]string{"--parallel"}, "see shinsoku run --help"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parseRun(c.args, 8)
			var u usageError
			if !errors.As(err, &u) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want a usage error with %q", err, c.want)
			}
		})
	}
}

func TestCombineKeepsTheFilterWhenTheSelectionAgreesWithNone(t *testing.T) {
	g := testGate("a", "b", "c")
	got := combine(map[string][]string{"a": {"p1", "p2"}, "b": {"p3"}}, map[string][]string{"a": {"p2", "p9"}, "b": {"p4"}, "c": {"p5"}}, g)
	want := map[string][]string{"a": {"p2"}, "b": {"p4"}, "c": {"p5"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func testGate(ids ...string) port.Gate {
	g := port.Gate{Name: "check"}
	for _, id := range ids {
		g.Steps = append(g.Steps, port.Step{ID: id, Run: []string{"true"}})
	}
	return g
}
