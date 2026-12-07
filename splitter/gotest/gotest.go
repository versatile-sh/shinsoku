// Package gotest is the port.Splitter for Go tests: packages and top-level tests packed into shards by recorded time.
package gotest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/versatile-sh/gate-engine/port"
	"github.com/versatile-sh/gate-engine/split/gotest"
)

// Name is the name the splitter is registered under: split.by in gate.yml.
const Name = "gotest"

const resultsRedirect = ` > "$GATE_RESULTS"`

var reservedFlags = []string{"run", "skip", "json", "list"}

var refusedFlags = map[string]string{
	"bench":    "each bucket of a split package would run every benchmark again",
	"fuzz":     "fuzzing runs one target for a duration, which no shard can share",
	"failfast": "it stops a package at its first failure, so the shards and the unsplit run would test different sets",
}

const oneFile = "every shard would write the same file, so the last one to end wins"

var outputFlags = []string{"coverprofile", "cpuprofile", "memprofile", "blockprofile", "mutexprofile", "trace", "outputdir", "o"}

const (
	cutNote     = "tests of a cut package run in separate processes: they must not depend on one another, on shared process state or on one package timeout"
	timeoutNote = "-timeout and timeout: apply to each shard, not to the whole step"
)

const stderrLines = 10

// Splitter implements port.Splitter over the go tool, which it runs through Runner.
type Splitter struct {
	Runner gotest.Runner
}

// CLI runs a command with environ and returns its standard output; a failure carries the last lines of standard error.
type CLI struct {
	Environ []string
}

// Run implements gotest.Runner.
func (c CLI) Run(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env = dir, c.Environ
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, lastLines(stderr.String(), stderrLines))
	}
	return out, nil
}

// WithEnv returns a CLI whose environment also holds env, which wins over Environ: the listing sees what the step sees.
func (c CLI) WithEnv(env map[string]string) gotest.Runner {
	out := slices.Clone(c.Environ)
	for _, k := range slices.Sorted(maps.Keys(env)) {
		out = slices.DeleteFunc(out, func(kv string) bool { return strings.HasPrefix(kv, k+"=") })
		out = append(out, k+"="+env[k])
	}
	return CLI{Environ: out}
}

func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

type envRunner interface {
	WithEnv(env map[string]string) gotest.Runner
}

type options struct {
	packages    []string
	flags       string
	allowCached bool
	cutTests    bool
	template    string
}

// DefaultCommand is the command template of a split step without command: in its split options.
const DefaultCommand = "go test {flags} {packages}"

func parse(step port.Step) (options, error) {
	if step.Split == nil {
		return options{}, invalid(step.ID, "is not a split step", "add split: to the step")
	}
	o := options{packages: []string{"./..."}, template: DefaultCommand}
	for key, vals := range step.Split.Options {
		switch key {
		case "packages":
			if len(vals) == 0 {
				return options{}, invalid(step.ID, "has an empty packages list", `list package patterns, for example packages: ["./..."]`)
			}
			o.packages = vals
		case "flags":
			o.flags = strings.Join(strings.Fields(strings.Join(vals, " ")), " ")
		case "allow-cached", "tests":
			if len(vals) != 1 || (vals[0] != "true" && vals[0] != "false") {
				return options{}, invalid(step.ID, fmt.Sprintf("has a %s that is not true or false", key), fmt.Sprintf("set %s: true, or remove it", key))
			}
			if key == "tests" {
				o.cutTests = vals[0] == "true"
			} else {
				o.allowCached = vals[0] == "true"
			}
		case "command":
			if len(vals) != 1 || !strings.Contains(vals[0], "{flags}") || !strings.Contains(vals[0], "{packages}") {
				return options{}, invalid(step.ID, "has a command without both {flags} and {packages}", "write a template such as "+DefaultCommand+"; the command must accept -json, -run and -skip where {flags} stands")
			}
			o.template = strings.Join(strings.Fields(vals[0]), " ")
		default:
			return options{}, invalid(step.ID, fmt.Sprintf("has the unknown gotest option %q", key), "gotest takes packages, flags, command, tests and allow-cached")
		}
	}
	if err := checkFlags(step.ID, o); err != nil {
		return options{}, err
	}
	if err := checkFixed(step.ID, "its command", templateText(o.template)); err != nil {
		return options{}, err
	}
	if err := checkFixed(step.ID, "GOFLAGS in its env", step.Env["GOFLAGS"]); err != nil {
		return options{}, err
	}
	want := command(o.template, o.flags, o.packages)
	if len(step.Run) != 1 || strings.Join(strings.Fields(step.Run[0]), " ") != want {
		return options{}, invalid(step.ID, "has a run that does not match its split options", fmt.Sprintf("set run: %s, so the unsplit run and the shards test the same packages with the same flags", want))
	}
	return o, nil
}

func flagName(f string) (name, value string, hasValue bool) {
	name, value, hasValue = strings.Cut(strings.TrimLeft(f, "-"), "=")
	return strings.TrimPrefix(name, "test."), value, hasValue
}

func refuseFlag(id, where, f string) error {
	if !strings.HasPrefix(f, "-") {
		return nil
	}
	name, _, _ := flagName(f)
	switch {
	case slices.Contains(reservedFlags, name):
		return invalid(id, fmt.Sprintf("has the flag %s in %s, which gate sets on each shard", f, where), "remove it")
	case slices.Contains(outputFlags, name):
		return invalid(id, fmt.Sprintf("has the flag %s in %s, which a split cannot honour: %s", f, where, oneFile), "remove it, or run it in a step without split")
	}
	if why, ok := refusedFlags[name]; ok {
		return invalid(id, fmt.Sprintf("has the flag %s in %s, which a split cannot honour: %s", f, where, why), "remove it, or run it in a step without split")
	}
	return nil
}

func checkFixed(id, where, text string) error {
	for _, f := range strings.Fields(text) {
		if err := refuseFlag(id, where, f); err != nil {
			return err
		}
	}
	return nil
}

func templateText(template string) string {
	return strings.NewReplacer("{flags}", " ", "{packages}", " ").Replace(template)
}

func checkFlags(id string, o options) error {
	fields := strings.Fields(o.flags)
	countOne := false
	for i, f := range fields {
		if !strings.HasPrefix(f, "-") {
			continue
		}
		if err := refuseFlag(id, "flags", f); err != nil {
			return err
		}
		name, value, hasValue := flagName(f)
		if name == "count" && ((hasValue && value == "1") || (!hasValue && i+1 < len(fields) && fields[i+1] == "1")) {
			countOne = true
		}
	}
	if !countOne && !o.allowCached {
		return invalid(id, "has flags without -count=1, so go test may replay cached results and the shards would prove nothing and record zero times", "add -count=1 to flags and to run, or set allow-cached: true to accept cached results")
	}
	return nil
}

func command(template, flags string, packages []string) string {
	quoted := make([]string, len(packages))
	for i, p := range packages {
		quoted[i] = quote(p)
	}
	out := strings.ReplaceAll(template, "{flags}", flags)
	return strings.Join(strings.Fields(strings.ReplaceAll(out, "{packages}", strings.Join(quoted, " "))), " ")
}

// Whole returns run with -json added where {flags} stands and its stream sent to $GATE_RESULTS.
// Run must be the split's command template filled with its flags and packages.
func (Splitter) Whole(step port.Step) ([]string, error) {
	o, err := parse(step)
	if err != nil {
		return nil, err
	}
	return []string{command(o.template, strings.TrimSpace("-json "+o.flags), o.packages) + resultsRedirect}, nil
}

// Plan packs the listed packages into shards by recorded time; when no listed package has one it spreads them over Fallback shards.
// Listing uses the build flags of flags (-tags, -race, -mod…), so it sees the files the shards compile.
func (s Splitter) Plan(ctx context.Context, req port.SplitRequest) (port.SplitPlan, error) {
	_, _, out, err := s.plan(ctx, req)
	return out, err
}

// Verify plans like Plan, then lists every package and test again and fails unless each runs in exactly one shard.
func (s Splitter) Verify(ctx context.Context, req port.SplitRequest) (port.SplitPlan, error) {
	g, inner, out, err := s.plan(ctx, req)
	if err != nil {
		return port.SplitPlan{}, err
	}
	if err := g.VerifyPlan(ctx, inner); err != nil {
		return out, fmt.Errorf("step %q: %w", req.Step.ID, err)
	}
	return out, nil
}

var boolBuildFlags = []string{"race", "msan", "asan"}

var valueBuildFlags = []string{"tags", "mod", "modfile", "overlay"}

func buildFlags(flags string) []string {
	var out []string
	fields := strings.Fields(flags)
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		name, _, hasValue := strings.Cut(strings.TrimLeft(f, "-"), "=")
		switch {
		case !strings.HasPrefix(f, "-"):
		case slices.Contains(boolBuildFlags, name):
			out = append(out, f)
		case slices.Contains(valueBuildFlags, name) && hasValue:
			out = append(out, f)
		case slices.Contains(valueBuildFlags, name) && i+1 < len(fields):
			out = append(out, f, fields[i+1])
			i++
		}
	}
	return out
}

type listing struct {
	inner gotest.Runner
	flags []string
}

func (l listing) Run(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	switch {
	case name != "go" || len(args) == 0:
	case args[0] == "list":
		args = slices.Concat(args[:1], l.flags, args[1:])
	case args[0] == "test" && len(args) > 1 && args[1] == "-list":
		args = slices.Concat(args[:1], l.flags, args[1:])
	}
	return l.inner.Run(ctx, dir, name, args...)
}

func (s Splitter) runner(flags string, env map[string]string) gotest.Runner {
	r := s.Runner
	if e, ok := r.(envRunner); ok && len(env) > 0 {
		r = e.WithEnv(env)
	}
	if extra := buildFlags(flags); len(extra) > 0 && r != nil {
		r = listing{inner: r, flags: extra}
	}
	return r
}

// Validate refuses a split step whose effective GOFLAGS, as go env reports it with the step's env, holds a flag
// a split cannot honour; gate runs it before anything runs, in serial and parallel runs alike.
func (s Splitter) Validate(ctx context.Context, req port.SplitRequest) error {
	o, err := parse(req.Step)
	if err != nil {
		return err
	}
	r := s.runner(o.flags, req.Step.Env)
	if r == nil {
		return fmt.Errorf("gotest splitter: %w: nil runner", gotest.ErrInvalidInput)
	}
	out, err := r.Run(ctx, filepath.Join(req.Root, req.Step.Dir), "go", "env", "GOFLAGS")
	if err != nil {
		return fmt.Errorf("step %q: read GOFLAGS: %w", req.Step.ID, err)
	}
	return checkFixed(req.Step.ID, "the effective GOFLAGS", string(out))
}

func (s Splitter) gotest(flags string, env map[string]string) (*gotest.Go, error) {
	g, err := gotest.New(s.runner(flags, env))
	if err != nil {
		return nil, fmt.Errorf("gotest splitter: %w", err)
	}
	return g, nil
}

func (s Splitter) plan(ctx context.Context, req port.SplitRequest) (*gotest.Go, gotest.Plan, port.SplitPlan, error) {
	o, err := parse(req.Step)
	if err != nil {
		return nil, gotest.Plan{}, port.SplitPlan{}, err
	}
	if err := s.Validate(ctx, req); err != nil {
		return nil, gotest.Plan{}, port.SplitPlan{}, err
	}
	g, err := s.gotest(o.flags, req.Step.Env)
	if err != nil {
		return nil, gotest.Plan{}, port.SplitPlan{}, err
	}
	opts := gotest.Options{CutTests: o.cutTests,
		Dir: filepath.Join(req.Root, req.Step.Dir), Patterns: o.packages, Times: unflatten(req.Times),
		Target: req.Step.Split.Target, Count: req.Step.Split.Shards, Flags: strings.TrimSpace("-json " + o.flags),
		Command: o.template + resultsRedirect, ListFlags: buildFlags(o.flags), Empty: `: > "$GATE_RESULTS"`,
	}
	balanced, unknown, err := s.covered(ctx, g, opts)
	if err != nil {
		return nil, gotest.Plan{}, port.SplitPlan{}, fmt.Errorf("step %q: %w", req.Step.ID, err)
	}
	note := ""
	if !balanced {
		note = "no recorded times yet, so packages are spread evenly by count; the next gate run records them"
		if opts.Target > 0 {
			opts.Target, opts.Count = 0, max(1, req.Fallback)
		}
	}
	inner, err := g.Plan(ctx, opts)
	if err != nil {
		return nil, gotest.Plan{}, port.SplitPlan{}, fmt.Errorf("step %q: %w", req.Step.ID, err)
	}
	out := port.SplitPlan{Balanced: balanced, Note: note, Cut: inner.Cut}
	for _, sh := range inner.Shards {
		out.Shards = append(out.Shards, port.Shard{Run: []string{sh.Command}, Estimate: sh.Cost})
	}
	if balanced && len(unknown) > 0 {
		out.Note = appendNote(out.Note, fmt.Sprintf("%s never measured, so estimated: %s (a package is measured only when its shard passes)", plural(len(unknown), "package"), listed(unknown)))
	}
	for _, u := range inner.Unsplit {
		out.Note = appendNote(out.Note, fmt.Sprintf("%s %s", u.Package, u.Reason))
	}
	if len(inner.Cut) > 0 {
		out.Note = appendNote(out.Note, cutNote)
	}
	if req.Step.Timeout > 0 || hasFlag(o.flags, "timeout") {
		out.Note = appendNote(out.Note, timeoutNote)
	}
	return g, inner, out, nil
}

func hasFlag(flags, want string) bool {
	return slices.ContainsFunc(strings.Fields(flags), func(f string) bool {
		name, _, _ := flagName(f)
		return strings.HasPrefix(f, "-") && name == want
	})
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func listed(names []string) string {
	const shown = 5
	if len(names) <= shown {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:shown], ", "), len(names)-shown)
}

func (Splitter) covered(ctx context.Context, g *gotest.Go, opts gotest.Options) (bool, []string, error) {
	if len(opts.Times.Packages) == 0 && len(opts.Times.Tests) == 0 {
		return false, nil, nil
	}
	pkgs, err := g.ListPackages(ctx, opts.Dir, opts.Patterns)
	if err != nil {
		return false, nil, err
	}
	var unknown []string
	for _, p := range pkgs {
		if _, ok := opts.Times.Packages[p]; !ok && len(opts.Times.Tests[p]) == 0 {
			unknown = append(unknown, p)
		}
	}
	return len(unknown) < len(pkgs), unknown, nil
}

type event struct {
	Action      string
	Package     string
	ImportPath  string
	Test        string
	Output      string
	FailedBuild string
}

// Package results: the package passed, failed, failed to build, or had no test files.
const (
	PackagePassed      = "pass"
	PackageFailed      = "fail"
	PackageBuildFailed = "build-failed"
	PackageNoTests     = "no-tests"
)

func packageResult(e event) string {
	switch {
	case e.FailedBuild != "":
		return PackageBuildFailed
	case e.Action == "skip":
		return PackageNoTests
	case e.Action == "fail":
		return PackageFailed
	default:
		return PackagePassed
	}
}

// Check lists the packages and tests again, with the step's env and build flags in req.Root, and fails unless each
// package ran in exactly one shard and each top-level test of a package in req.Cut or in several shards ran once.
func (s Splitter) Check(ctx context.Context, req port.SplitRequest, ran []port.ShardResults) error {
	o, err := parse(req.Step)
	if err != nil {
		return err
	}
	g, err := s.gotest(o.flags, req.Step.Env)
	if err != nil {
		return err
	}
	shards := make([]gotest.Ran, len(ran))
	for i, r := range ran {
		shards[i].Tests = map[string][]string{}
		for _, p := range r.Packages {
			shards[i].Packages = append(shards[i].Packages, p.Name)
		}
		for _, t := range r.Tests {
			name := strings.TrimPrefix(t.Name, t.Package+".")
			if t.Package == "" || strings.Contains(name, "/") {
				continue
			}
			shards[i].Tests[t.Package] = append(shards[i].Tests[t.Package], name)
		}
	}
	if err := g.CheckRanCut(ctx, filepath.Join(req.Root, req.Step.Dir), o.packages, shards, req.Cut); err != nil {
		return fmt.Errorf("step %q: %w", req.Step.ID, err)
	}
	return nil
}

// Read parses a go test -json stream: unit times, the result of every test and subtest, and the stream as text in log.
func (Splitter) Read(results io.Reader, log io.Writer) (port.ShardResults, error) {
	data, err := io.ReadAll(results)
	if err != nil {
		return port.ShardResults{}, fmt.Errorf("read test results: %w", err)
	}
	times, err := gotest.ReadTimes(bytes.NewReader(data))
	if err != nil {
		return port.ShardResults{}, err
	}
	out := port.ShardResults{Times: flatten(times)}
	if log == nil {
		log = io.Discard
	}
	text := bufio.NewWriter(log)
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), 64<<20)
	for sc.Scan() {
		line := sc.Bytes()
		var e event
		if len(line) == 0 || line[0] != '{' || json.Unmarshal(line, &e) != nil {
			_, _ = text.Write(append(slices.Clone(line), '\n'))
			continue
		}
		switch e.Action {
		case "output", "build-output":
			_, _ = text.WriteString(e.Output)
		case "pass", "fail", "skip":
			if e.Test != "" {
				out.Tests = append(out.Tests, port.TestResult{Name: e.Package + "." + e.Test, Result: e.Action, Package: e.Package})
				continue
			}
			if e.Package != "" {
				out.Packages = append(out.Packages, port.TestResult{Name: e.Package, Result: packageResult(e), Package: e.Package})
			}
		}
	}
	if err := sc.Err(); err != nil {
		return port.ShardResults{}, fmt.Errorf("read test results: %w", err)
	}
	if err := text.Flush(); err != nil {
		return port.ShardResults{}, fmt.Errorf("write test log: %w", err)
	}
	return out, nil
}

func flatten(t gotest.Times) map[string]time.Duration {
	out := make(map[string]time.Duration, len(t.Packages))
	for p, d := range t.Packages {
		out[p] = d
	}
	for p, tests := range t.Tests {
		for name, d := range tests {
			out[p+" "+name] = d
		}
	}
	return out
}

func unflatten(m map[string]time.Duration) gotest.Times {
	t := gotest.Times{Packages: map[string]time.Duration{}, Tests: map[string]map[string]time.Duration{}}
	for key, d := range m {
		pkg, name, isTest := strings.Cut(key, " ")
		if !isTest {
			t.Packages[pkg] = d
			continue
		}
		if t.Tests[pkg] == nil {
			t.Tests[pkg] = map[string]time.Duration{}
		}
		t.Tests[pkg][name] = d
	}
	return t
}

var safeWord = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)

func quote(s string) string {
	if safeWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func appendNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

func invalid(step, problem, fix string) error {
	return fmt.Errorf("step %q %s (fix: %s): %w", step, problem, fix, port.ErrInvalid)
}
