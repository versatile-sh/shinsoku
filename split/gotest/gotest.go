// Package gotest turns Go packages and their top-level tests into balanced shard commands.
package gotest

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/balance"
)

// DefaultCommand is the shard command template used when Options.Command is empty.
const DefaultCommand = "go test {flags} {packages}"

// ListPattern is the -list pattern that selects every test, fuzz target and example.
const ListPattern = "^Test|^Fuzz|^Example"

// ErrInvalidInput reports options that cannot produce a plan.
var ErrInvalidInput = balance.ErrInvalidInput

// ErrIncomplete reports a plan that misses or repeats a package or a test.
var ErrIncomplete = balance.ErrIncomplete

// Runner runs a command in a directory and returns its standard output.
type Runner interface {
	Run(ctx context.Context, dir, name string, args ...string) ([]byte, error)
}

// Go lists and plans Go tests through an injected Runner.
type Go struct {
	run Runner
}

// New returns a Go that runs the go tool through r.
func New(r Runner) (*Go, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: nil runner", ErrInvalidInput)
	}
	return &Go{run: r}, nil
}

// Options describes what to plan: packages, recorded times, one of Target or Count, the command, and whether
// a package over the target is cut by test (CutTests); ListFlags feed go list and Empty runs when nothing is left.
type Options struct {
	Dir       string
	Patterns  []string
	Times     Times
	Target    time.Duration
	Count     int
	Command   string
	Flags     string
	ListFlags []string
	Empty     string
	CutTests  bool
}

// PatternBudget is the longest -run or -skip pattern a bucket may carry; a package whose cut needs more stays whole.
const PatternBudget = 64 << 10

// Shard is one command to run: whole packages, a -run bucket or the -skip remainder of one package,
// or, when Rest is set, every package the patterns match at run time except Exclude.
type Shard struct {
	Packages []string
	Tests    []string
	Run      string
	Skip     string
	Rest     bool
	Exclude  []string
	Cost     time.Duration
	Command  string
}

// Unsplit names an oversized package that stays whole, and why.
type Unsplit struct {
	Package string
	Reason  string
}

// Plan is the ordered list of shards for the listed packages, the packages left whole and the packages cut by test.
type Plan struct {
	Dir      string
	Patterns []string
	Shards   []Shard
	Unsplit  []Unsplit
	Quality  balance.Quality
	Cut      []string
}

// ListPackages returns the import paths that go list resolves for patterns, ./... when none are given.
func (g *Go) ListPackages(ctx context.Context, dir string, patterns []string) ([]string, error) {
	out, err := g.run.Run(ctx, dir, "go", append([]string{"list"}, orAll(patterns)...)...)
	if err != nil {
		return nil, fmt.Errorf("go list %s: %w", strings.Join(orAll(patterns), " "), err)
	}
	var pkgs []string
	for line := range strings.Lines(string(out)) {
		if p := strings.TrimSpace(line); p != "" {
			pkgs = append(pkgs, p)
		}
	}
	return pkgs, nil
}

// ListTests returns the top-level tests, fuzz targets and examples of pkg, in go test -list order.
func (g *Go) ListTests(ctx context.Context, dir, pkg string) ([]string, error) {
	out, err := g.run.Run(ctx, dir, "go", "test", "-list", ListPattern, pkg)
	if err != nil {
		return nil, fmt.Errorf("list tests of %s: %w", pkg, err)
	}
	var names []string
	for line := range strings.Lines(string(out)) {
		name := strings.TrimSpace(line)
		if strings.ContainsAny(name, " \t") {
			continue
		}
		if strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Fuzz") || strings.HasPrefix(name, "Example") {
			names = append(names, name)
		}
	}
	return names, nil
}

// Plan packs whole packages by recorded time; with CutTests it also cuts each package over the target by top-level test.
// A package over the target that stays whole is named in Plan.Unsplit; with no listed package the plan has no shard.
func (g *Go) Plan(ctx context.Context, opts Options) (Plan, error) {
	tmpl := opts.Command
	if tmpl == "" {
		tmpl = DefaultCommand
	}
	if !strings.Contains(tmpl, "{packages}") {
		return Plan{}, fmt.Errorf("%w: command %q has no {packages}", ErrInvalidInput, tmpl)
	}
	pkgs, err := g.ListPackages(ctx, opts.Dir, opts.Patterns)
	if err != nil {
		return Plan{}, err
	}
	if len(pkgs) == 0 {
		return Plan{Dir: opts.Dir, Patterns: slices.Clone(opts.Patterns)}, nil
	}
	units := make([]balance.Unit, len(pkgs))
	for i, p := range pkgs {
		units[i] = packageUnit(p, opts.Times)
	}
	split, err := balance.Split(units, balance.Options{Target: opts.Target, Count: opts.Count})
	if err != nil {
		return Plan{}, fmt.Errorf("balance packages: %w", err)
	}
	plan := Plan{Dir: opts.Dir, Patterns: slices.Clone(opts.Patterns)}
	var named []string
	for _, s := range split.Shards {
		named = append(named, s.IDs...)
		if !s.Oversized {
			plan.Shards = append(plan.Shards, Shard{Packages: s.IDs, Cost: s.Cost})
			continue
		}
		pkg := s.IDs[0]
		if !opts.CutTests {
			plan.Shards = append(plan.Shards, Shard{Packages: s.IDs, Cost: s.Cost})
			plan.Unsplit = append(plan.Unsplit, Unsplit{Package: pkg, Reason: fmt.Sprintf("over target, whole (est %s)", s.Cost.Round(time.Millisecond))})
			continue
		}
		buckets, reason := g.buckets(ctx, opts, pkg)
		if reason != "" {
			plan.Shards = append(plan.Shards, Shard{Packages: s.IDs, Cost: s.Cost})
			plan.Unsplit = append(plan.Unsplit, Unsplit{Package: pkg, Reason: "over target, whole: " + reason})
			continue
		}
		plan.Cut = append(plan.Cut, pkg)
		plan.Shards = append(plan.Shards, buckets...)
	}
	plan.Shards = append(plan.Shards, Shard{Rest: true, Exclude: slices.Sorted(slices.Values(named))})
	var costs []time.Duration
	for i := range plan.Shards {
		plan.Shards[i].Command = render(tmpl, plan.Shards[i], opts)
		if !plan.Shards[i].Rest && plan.Shards[i].Skip == "" {
			costs = append(costs, plan.Shards[i].Cost)
		}
	}
	slices.SortStableFunc(plan.Shards, func(a, b Shard) int {
		if a.Rest != b.Rest {
			if a.Rest {
				return 1
			}
			return -1
		}
		if a.Cost != b.Cost {
			if a.Cost > b.Cost {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Command, b.Command)
	})
	plan.Quality = balance.Measure(costs)
	return plan, nil
}

// VerifyPlan re-lists packages and tests and fails unless every one runs in exactly one shard.
// Known limit: -run buckets miss TestMain-only differences and run-time test names; benchmarks are out of scope.
func (g *Go) VerifyPlan(ctx context.Context, plan Plan) error {
	pkgs, err := g.ListPackages(ctx, plan.Dir, plan.Patterns)
	if err != nil {
		return err
	}
	listed := map[string]bool{}
	for _, p := range pkgs {
		listed[p] = true
	}
	whole := map[string]int{}
	parts := map[string][]Shard{}
	var rests []Shard
	for _, s := range plan.Shards {
		switch {
		case s.Rest:
			rests = append(rests, s)
			continue
		case s.Run == "" && s.Skip == "":
			for _, p := range s.Packages {
				whole[p]++
			}
			continue
		}
		if len(s.Packages) != 1 {
			return fmt.Errorf("%w: a test bucket must name one package, got %v", ErrIncomplete, s.Packages)
		}
		parts[s.Packages[0]] = append(parts[s.Packages[0]], s)
	}
	var missing, doubled, unexpected []string
	for _, p := range pkgs {
		n := whole[p]
		if len(parts[p]) > 0 {
			n++
		}
		for _, r := range rests {
			if !slices.Contains(r.Exclude, p) {
				n++
			}
		}
		switch {
		case n == 0:
			missing = append(missing, p)
		case n > 1:
			doubled = append(doubled, p)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(whole)) {
		if !listed[p] {
			unexpected = append(unexpected, p)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(parts)) {
		if !listed[p] {
			if whole[p] == 0 {
				unexpected = append(unexpected, p)
			}
			continue
		}
		m, d, u, err := g.verifyBuckets(ctx, plan.Dir, p, parts[p])
		if err != nil {
			return err
		}
		missing, doubled, unexpected = append(missing, m...), append(doubled, d...), append(unexpected, u...)
	}
	return balance.Problem(missing, doubled, unexpected)
}

func (g *Go) verifyBuckets(ctx context.Context, dir, pkg string, buckets []Shard) (missing, doubled, unexpected []string, err error) {
	tests, err := g.ListTests(ctx, dir, pkg)
	if err != nil {
		return nil, nil, nil, err
	}
	patterns := make([]*regexp.Regexp, len(buckets))
	for i, b := range buckets {
		pattern := b.Run
		if b.Skip != "" {
			pattern = b.Skip
		}
		if patterns[i], err = regexp.Compile(pattern); err != nil {
			return nil, nil, nil, fmt.Errorf("%w: bucket of %s has a bad pattern: %w", ErrIncomplete, pkg, err)
		}
	}
	listed := map[string]bool{}
	for _, name := range tests {
		listed[name] = true
		n := 0
		for i, re := range patterns {
			if re.MatchString(name) == (buckets[i].Skip == "") {
				n++
			}
		}
		switch {
		case n == 0:
			missing = append(missing, pkg+"."+name)
		case n > 1:
			doubled = append(doubled, pkg+"."+name)
		}
	}
	named := map[string]int{}
	for _, b := range buckets {
		for _, name := range b.Tests {
			named[name]++
		}
	}
	for _, name := range slices.Sorted(maps.Keys(named)) {
		switch {
		case !listed[name]:
			unexpected = append(unexpected, pkg+"."+name)
		case named[name] > 1 && !slices.Contains(doubled, pkg+"."+name):
			doubled = append(doubled, pkg+"."+name)
		}
	}
	return missing, doubled, unexpected, nil
}

func (g *Go) buckets(ctx context.Context, opts Options, pkg string) ([]Shard, string) {
	tests, err := g.ListTests(ctx, opts.Dir, pkg)
	if err != nil {
		return nil, err.Error()
	}
	if len(tests) == 0 {
		return nil, "no tests listed"
	}
	skip := RunPattern(tests)
	if len(skip) > PatternBudget {
		return nil, fmt.Sprintf("its test names need a %d-byte -skip pattern, over the %d-byte budget", len(skip), PatternBudget)
	}
	recorded := opts.Times.Tests[pkg]
	units := make([]balance.Unit, len(tests))
	for i, name := range tests {
		d, ok := recorded[name]
		units[i] = balance.Unit{ID: name, Cost: d, Known: ok}
	}
	split, err := balance.Split(units, balance.Options{Target: opts.Target, Count: opts.Count})
	if err != nil {
		return nil, err.Error()
	}
	if len(split.Shards) < 2 {
		return nil, "one test bucket"
	}
	out := make([]Shard, len(split.Shards), len(split.Shards)+1)
	for i, s := range split.Shards {
		out[i] = Shard{Packages: []string{pkg}, Tests: s.IDs, Run: RunPattern(s.IDs), Cost: s.Cost}
	}
	return append(out, Shard{Packages: []string{pkg}, Skip: skip}), ""
}

// RunPattern returns an anchored -run pattern that matches exactly the given top-level names.
func RunPattern(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = regexp.QuoteMeta(n)
	}
	return "^(" + strings.Join(quoted, "|") + ")$"
}

func packageUnit(pkg string, t Times) balance.Unit {
	if d, ok := t.Packages[pkg]; ok {
		return balance.Unit{ID: pkg, Cost: d, Known: true}
	}
	tests, ok := t.Tests[pkg]
	if !ok || len(tests) == 0 {
		return balance.Unit{ID: pkg}
	}
	var sum time.Duration
	for _, d := range tests {
		sum += d
	}
	return balance.Unit{ID: pkg, Cost: sum, Known: true}
}

func render(tmpl string, s Shard, opts Options) string {
	if s.Rest {
		return renderRest(tmpl, s, opts)
	}
	flags := opts.Flags
	if s.Run != "" {
		flags = strings.TrimSpace(flags + " -run " + shellQuote(s.Run))
	}
	if s.Skip != "" {
		flags = strings.TrimSpace(flags + " -skip " + shellQuote(s.Skip))
	}
	args := make([]string, 0, len(s.Packages))
	for _, p := range s.Packages {
		args = append(args, shellQuote(p))
	}
	return fill(tmpl, flags, strings.Join(args, " "))
}

func fill(tmpl, flags, packages string) string {
	if flags == "" {
		tmpl = strings.ReplaceAll(tmpl, "{flags} ", "")
	}
	tmpl = strings.ReplaceAll(tmpl, "{flags}", flags)
	return strings.ReplaceAll(tmpl, "{packages}", packages)
}

func renderRest(tmpl string, s Shard, opts Options) string {
	list := []string{"go", "list"}
	for _, f := range opts.ListFlags {
		list = append(list, shellQuote(f))
	}
	for _, p := range orAll(opts.Patterns) {
		list = append(list, shellQuote(p))
	}
	filter := `shinsoku_rest=$shinsoku_list`
	if len(s.Exclude) > 0 {
		end := marker(s.Exclude)
		filter = "shinsoku_rest=$(printf '%s\\n' \"$shinsoku_list\" | grep -vxF -f /dev/fd/3 3<<'" + end + "'\n" + strings.Join(s.Exclude, "\n") + "\n" + end + "\n)"
	}
	empty := opts.Empty
	if empty == "" {
		empty = ":"
	}
	return fmt.Sprintf("shinsoku_list=$(%s) || exit $?\n%s\nif [ -n \"$shinsoku_rest\" ]; then %s; else %s; fi", strings.Join(list, " "), filter, fill(tmpl, opts.Flags, "$shinsoku_rest"), empty)
}

const excludeEnd = "SHINSOKU_EXCLUDE"

func marker(lines []string) string {
	end := excludeEnd
	for slices.Contains(lines, end) {
		end += "_"
	}
	return end
}

var safeWord = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)

func shellQuote(s string) string {
	if safeWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func orAll(patterns []string) []string {
	if len(patterns) == 0 {
		return []string{"./..."}
	}
	return patterns
}

// Ran is what one shard ran: every package it reported a result for and the top-level tests it ran in each.
type Ran struct {
	Packages []string
	Tests    map[string][]string
}

// CheckRan lists the packages again and fails unless each ran in exactly one shard (or, when it ran in several,
// each of its listed top-level tests ran in exactly one of them) and no package outside the listing ran.
func (g *Go) CheckRan(ctx context.Context, dir string, patterns []string, ran []Ran) error {
	return g.CheckRanCut(ctx, dir, patterns, ran, nil)
}

// CheckRanCut is CheckRan that also checks test by test every package of cut, the packages the plan cut by test,
// however many shards reported it.
func (g *Go) CheckRanCut(ctx context.Context, dir string, patterns []string, ran []Ran, cut []string) error {
	pkgs, err := g.ListPackages(ctx, dir, patterns)
	if err != nil {
		return err
	}
	shardsOf := map[string][]int{}
	for i, r := range ran {
		for _, p := range slices.Compact(slices.Sorted(slices.Values(r.Packages))) {
			shardsOf[p] = append(shardsOf[p], i)
		}
	}
	var missing, doubled, unexpected []string
	for p := range shardsOf {
		if !slices.Contains(pkgs, p) {
			unexpected = append(unexpected, p)
		}
	}
	for _, p := range pkgs {
		switch {
		case len(shardsOf[p]) == 0:
			missing = append(missing, p)
		case len(shardsOf[p]) == 1 && !slices.Contains(cut, p):
		default:
			m, d, err := g.checkTests(ctx, dir, p, shardsOf[p], ran, slices.Contains(cut, p))
			if err != nil {
				return err
			}
			missing, doubled = append(missing, m...), append(doubled, d...)
		}
	}
	return balance.Problem(missing, doubled, unexpected)
}

func (g *Go) checkTests(ctx context.Context, dir, pkg string, shards []int, ran []Ran, cut bool) (missing, doubled []string, err error) {
	where := map[string]int{}
	for _, i := range shards {
		for _, name := range slices.Compact(slices.Sorted(slices.Values(ran[i].Tests[pkg]))) {
			where[name]++
		}
	}
	if len(where) == 0 && !cut {
		return nil, nil, nil
	}
	tests, err := g.ListTests(ctx, dir, pkg)
	if err != nil {
		return nil, nil, err
	}
	for _, name := range tests {
		switch where[name] {
		case 0:
			missing = append(missing, pkg+"."+name)
		case 1:
		default:
			doubled = append(doubled, pkg+"."+name)
		}
	}
	return missing, doubled, nil
}
