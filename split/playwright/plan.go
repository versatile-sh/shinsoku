// Package playwright plans, runs and checks shards of a Playwright suite by recorded time.
// It runs npx playwright as an external program and depends only on the standard library.
package playwright

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Times maps a test id to a recorded duration. An absent id is unknown and takes the median of the known durations.
type Times map[string]time.Duration

// Runner runs a program in a directory and returns its standard output.
type Runner interface {
	Run(ctx context.Context, dir, name string, args ...string) ([]byte, error)
}

// Tests lists and plans a Playwright suite through an injected Runner.
type Tests struct {
	run Runner
}

// Options is the suite to plan. Level defaults to LevelFile. Reporters are added after json on every command.
type Options struct {
	Dir       string
	Projects  []string
	Times     Times
	Count     int
	Level     string
	Reporters []string
}

// Shard is one part of a plan. Lines are the --test-list rows for IDs, in the same order.
type Shard struct {
	Index int
	Count int
	IDs   []string
	Lines []string
	Cost  time.Duration
}

// Plan is one split. Balanced is false when commands use --shard because --test-list is unavailable.
// Median is the duration given to every test that has no recorded time.
type Plan struct {
	Dir       string
	Projects  []string
	Reporters []string
	Tests     []Test
	Shards    []Shard
	Balanced  bool
	Median    time.Duration
}

// New returns a Tests that runs Playwright through r.
func New(r Runner) (*Tests, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: nil runner", ErrInvalidInput)
	}
	return &Tests{run: r}, nil
}

// List runs npx playwright test --list --reporter=json and returns every test in the report.
// Projects, when set, are passed as repeated --project flags.
func (t *Tests) List(ctx context.Context, dir string, projects []string) ([]Test, error) {
	if dir == "" {
		return nil, fmt.Errorf("%w: empty directory", ErrInvalidInput)
	}
	args, err := listArgs(projects)
	if err != nil {
		return nil, err
	}
	out, err := t.run.Run(ctx, dir, "npx", args...)
	if err != nil {
		return nil, err
	}
	items, err := parse(out)
	if err != nil {
		return nil, err
	}
	tests := make([]Test, len(items))
	for i, item := range items {
		tests[i] = item.test
	}
	return tests, nil
}

// Plan lists the suite and packs it into Count shards, longest first into the lightest shard.
// When npx playwright test --help has no --test-list, commands use --shard i/n and Balanced is false.
func (t *Tests) Plan(ctx context.Context, opts Options) (Plan, error) {
	if opts.Dir == "" {
		return Plan{}, fmt.Errorf("%w: empty directory", ErrInvalidInput)
	}
	if opts.Count < 1 {
		return Plan{}, fmt.Errorf("%w: count must be positive", ErrInvalidInput)
	}
	level, err := levelOf(opts.Level)
	if err != nil {
		return Plan{}, err
	}
	if err := checkReporters(opts.Reporters); err != nil {
		return Plan{}, err
	}
	tests, err := t.List(ctx, opts.Dir, opts.Projects)
	if err != nil {
		return Plan{}, err
	}
	supported, err := t.testListSupported(ctx, opts.Dir)
	if err != nil {
		return Plan{}, err
	}
	parts, mid, err := piecesOf(tests, opts.Times, level)
	if err != nil {
		return Plan{}, err
	}
	byID := make(map[string]Test, len(tests))
	for _, test := range tests {
		byID[test.ID] = test
	}
	plan := Plan{
		Dir:       opts.Dir,
		Projects:  slices.Clone(opts.Projects),
		Reporters: slices.Clone(opts.Reporters),
		Tests:     tests,
		Balanced:  supported,
		Median:    mid,
	}
	if len(tests) == 0 {
		return plan, nil
	}
	for i, b := range partition(parts, opts.Count) {
		lines := make([]string, len(b.ids))
		for j, id := range b.ids {
			lines[j] = byID[id].listLine()
		}
		plan.Shards = append(plan.Shards, Shard{
			Index: i + 1,
			Count: opts.Count,
			IDs:   b.ids,
			Lines: lines,
			Cost:  b.cost,
		})
	}
	return plan, nil
}

// Select writes the shard's test list when the plan is balanced and returns the npx argv.
// An unbalanced plan returns npx playwright test --shard index/count and does not write a list.
func (p Plan) Select(index int, listPath string) ([]string, error) {
	var shard *Shard
	for i := range p.Shards {
		if p.Shards[i].Index == index {
			shard = &p.Shards[i]
			break
		}
	}
	if shard == nil {
		return nil, fmt.Errorf("%w: shard %d", ErrInvalidInput, index)
	}
	if !p.Balanced {
		return command("", shard.Index, shard.Count, false, p.Reporters, p.Projects), nil
	}
	if listPath == "" {
		return nil, fmt.Errorf("%w: empty test list path", ErrInvalidInput)
	}
	if err := WriteList(listPath, shard.Lines); err != nil {
		return nil, err
	}
	return command(listPath, shard.Index, shard.Count, true, p.Reporters, p.Projects), nil
}

func (t *Tests) testListSupported(ctx context.Context, dir string) (bool, error) {
	out, err := t.run.Run(ctx, dir, "npx", "playwright", "test", "--help")
	if err != nil {
		return false, err
	}
	return hasTestList(out), nil
}

func hasTestList(help []byte) bool {
	const flag = "--test-list"
	s := string(help)
	for {
		i := strings.Index(s, flag)
		if i < 0 {
			return false
		}
		rest := s[i+len(flag):]
		if rest == "" || !isFlagName(rest[0]) {
			return true
		}
		s = s[i+len(flag):]
	}
}

func isFlagName(c byte) bool {
	return c == '-' || c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func listArgs(projects []string) ([]string, error) {
	args := []string{"playwright", "test", "--list", "--reporter=json"}
	for _, project := range projects {
		if project == "" || strings.ContainsAny(project, "\r\n") {
			return nil, fmt.Errorf("%w: empty project", ErrInvalidInput)
		}
		args = append(args, "--project", project)
	}
	return args, nil
}

func levelOf(level string) (string, error) {
	if level == "" {
		return LevelFile, nil
	}
	if level != LevelFile && level != LevelTest {
		return "", fmt.Errorf("%w: level %q", ErrInvalidInput, level)
	}
	return level, nil
}

func checkReporters(reporters []string) error {
	for _, reporter := range reporters {
		if reporter == "" || strings.Contains(reporter, ",") || strings.ContainsAny(reporter, "\r\n") {
			return fmt.Errorf("%w: reporter %q", ErrInvalidInput, reporter)
		}
	}
	return nil
}

func command(listFile string, index, count int, balanced bool, reporters, projects []string) []string {
	args := []string{"npx", "playwright", "test"}
	if balanced {
		args = append(args, "--test-list", listFile)
	} else {
		args = append(args, "--shard", fmt.Sprintf("%d/%d", index, count))
	}
	flag := "json"
	if len(reporters) > 0 {
		flag += "," + strings.Join(reporters, ",")
	}
	args = append(args, "--reporter="+flag)
	for _, project := range projects {
		args = append(args, "--project", project)
	}
	return args
}
