package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/core/affect"
	"github.com/versatile-sh/shinsoku/core/filter"
	"github.com/versatile-sh/shinsoku/core/plan"
	"github.com/versatile-sh/shinsoku/port"
)

var filterOption = option{[]string{"filter"}, "<selector>", "select workspace packages: name or glob (web, @acme/*), ./dir/* or {./dir}, ...name (dependents),\nname... (dependencies), ^ to leave the package itself out, [from...to] or [ref] for changed packages, ! to exclude;\nrepeat the flag to union selectors"}

type filterValue struct{ list *[]string }

func (f filterValue) String() string {
	if f.list == nil {
		return ""
	}
	return strings.Join(*f.list, ",")
}

func (f filterValue) Set(v string) error {
	*f.list = append(*f.list, v)
	return nil
}

type changedFiles interface {
	Changed(ctx context.Context, dir, from, to string) ([]string, error)
}

func parseSelectors(raw []string) ([]filter.Selector, error) {
	out := make([]filter.Selector, 0, len(raw))
	for _, r := range raw {
		s, err := filter.Parse(r)
		if err != nil {
			return nil, badUsage(err.Error())
		}
		out = append(out, s)
	}
	return out, nil
}

func loadWorkspace(env Env) (port.Workspace, error) {
	w, ok, err := env.Registry.Workspace.Workspace(env.Dir)
	if err != nil {
		return port.Workspace{}, err
	}
	if !ok {
		return port.Workspace{}, badUsage(fmt.Sprintf("--filter selects workspace packages and %s holds no JS workspace (fix: run from the workspace root, or drop --filter)", env.Dir))
	}
	return w, nil
}

func selectPackages(ctx context.Context, env Env, g port.Gate, raw []string, stderr io.Writer) (map[string]bool, port.Workspace, error) {
	sels, err := parseSelectors(raw)
	if err != nil {
		return nil, port.Workspace{}, err
	}
	w, err := loadWorkspace(env)
	if err != nil {
		return nil, port.Workspace{}, err
	}
	names, notes, err := filter.Select(w, slices.Concat(affect.DefaultAlways, g.Always), sels, repoChanges(ctx, env))
	if err != nil {
		var syn filter.SyntaxError
		if errors.As(err, &syn) {
			return nil, port.Workspace{}, badUsage(err.Error())
		}
		return nil, port.Workspace{}, err
	}
	for _, n := range notes {
		fmt.Fprintln(stderr, "shinsoku: "+n)
	}
	set := map[string]bool{}
	for _, n := range names {
		set[n] = true
	}
	return set, w, nil
}

func repoChanges(ctx context.Context, env Env) filter.Changes {
	return func(r filter.Range) ([]string, error) {
		c, ok := env.Registry.Repo.(changedFiles)
		if !ok {
			return nil, badUsage("a [git range] needs a repository reader that lists changed files (fix: use the default git reader)")
		}
		files, err := c.Changed(ctx, env.Dir, r.From, r.To)
		if err != nil && !errors.Is(err, port.ErrShallow) {
			return nil, badUsage(err.Error())
		}
		return files, err
	}
}

func inPackages(g port.Gate, set map[string]bool) []string {
	var out []string
	for _, s := range g.Steps {
		if s.Package != "" && set[s.Package] {
			out = append(out, s.ID)
		}
	}
	return out
}

func scopeFiltered(ctx context.Context, env Env, g port.Gate, cfg port.Config, o runOptions, stderr io.Writer) (port.Gate, error) {
	if len(o.filters) == 0 {
		return scope(g, cfg, o)
	}
	set, _, err := selectPackages(ctx, env, g, o.filters, stderr)
	if err != nil {
		return port.Gate{}, err
	}
	var entries []string
	if len(o.tasks) == 0 {
		entries = inPackages(g, set)
	} else {
		keep := inPackages(g, set)
		for _, t := range o.tasks {
			if err := knownTask(g, cfg, t); err != nil {
				return port.Gate{}, err
			}
			for _, id := range plan.Named(g, t) {
				if slices.Contains(keep, id) {
					entries = append(entries, id)
				}
			}
		}
	}
	if len(entries) == 0 {
		g.Steps = nil
		return g, nil
	}
	if o.only {
		return plan.Only(g, entries)
	}
	return plan.Select(g, entries)
}

func packageDirs(w port.Workspace, set map[string]bool) []string {
	var out []string
	for _, p := range w.Packages {
		if set[p.Name] {
			out = append(out, "./"+filepath.ToSlash(p.Dir)+"/...")
		}
	}
	return out
}
