package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/versatile-sh/gate-engine/core/plan"
	"github.com/versatile-sh/gate-engine/gatefile"
	"github.com/versatile-sh/gate-engine/port"
)

func initCmd(ctx context.Context, env Env, args []string, stdout, stderr io.Writer) error {
	fs := newFlags("init", stderr)
	from := fs.String("from", "", "read the steps from a task runner: <source>:<arg>, for example mise:check")
	force := fs.Bool("force", false, "overwrite an existing gate.yml")
	expand := fs.String("expand", "", "nested tasks whose commands each become a step, chained in file order: task,task or all")
	independent := fs.String("independent", "", "expanded tasks whose commands do not depend on each other: task,task or all")
	positional, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(positional) > 0 {
		return badUsage("init takes no arguments: gate init [--from mise:<task>] [--expand task,task|all] [--independent task,task|all] [--force]")
	}
	path := filepath.Join(env.Dir, gatefile.Name)
	if _, err := os.Stat(path); err == nil && !*force {
		return fmt.Errorf("%s already exists (fix: gate init --force to overwrite it)", path)
	}
	data, summary, err := initContent(ctx, env, *from, port.SourceOptions{Expand: splitList(*expand), Independent: splitList(*independent)}, stderr)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	fmt.Fprintf(stdout, "wrote %s: %s\n", gatefile.Name, summary)
	if err := ignoreGateDir(env.Dir); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "next: gate plan, then gate run --serial --label reference, then gate run")
	return nil
}

func initContent(ctx context.Context, env Env, from string, opts port.SourceOptions, stderr io.Writer) ([]byte, string, error) {
	if from != "" {
		source, arg, err := env.Registry.source(from)
		if err != nil {
			return nil, "", err
		}
		return fromSource(ctx, env, source, arg, from, opts)
	}
	if detected := detect(env.Dir); detected != "" {
		source, arg, err := env.Registry.source(detected)
		if err == nil {
			data, summary, err := fromSource(ctx, env, source, arg, detected, opts)
			if err == nil {
				return data, summary, nil
			}
			fmt.Fprintf(stderr, "gate: %s: %v; writing a starter file instead\n", detected, err)
		}
	}
	return gatefile.Starter(), "a commented starter file; replace its commands with yours", nil
}

func fromSource(ctx context.Context, env Env, source port.StepSource, arg, spec string, opts port.SourceOptions) ([]byte, string, error) {
	g, err := source.Gate(ctx, env.Dir, arg, opts)
	if err != nil {
		return nil, "", err
	}
	if err := plan.Validate(g); err != nil {
		return nil, "", fmt.Errorf("%s produced an invalid gate: %w", spec, err)
	}
	data, err := gatefile.Encode(port.Config{Gates: []port.Gate{g}})
	if err != nil {
		return nil, "", err
	}
	summary := fmt.Sprintf("gate %s, %d steps from %s", g.Name, len(g.Steps), spec)
	if chains := chained(g); len(chains) > 0 {
		summary += fmt.Sprintf("\nchained in file order, as the task runner runs them: %s\nto let the commands of a task run in parallel: gate init --from %s --independent <task>|all --force", strings.Join(chains, ", "), spec)
	}
	return data, summary, nil
}

func detect(dir string) string {
	for _, name := range []string{"mise.toml", ".mise.toml"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return "mise:" + defaultGate
		}
	}
	return ""
}

func ignoreGateDir(dir string) error {
	path := filepath.Join(dir, ".gate", ".gitignore")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte("*\n"), 0o644)
}

func chained(g port.Gate) []string {
	var chains, cur []string
	flush := func() {
		if len(cur) > 0 {
			chains = append(chains, strings.Join(cur, " -> "))
		}
		cur = nil
	}
	for i, s := range g.Steps {
		if i == 0 || !slices.Contains(s.Needs, g.Steps[i-1].ID) {
			flush()
			continue
		}
		if len(cur) == 0 {
			cur = []string{g.Steps[i-1].ID}
		}
		cur = append(cur, s.ID)
	}
	flush()
	return chains
}
