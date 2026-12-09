package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/core/affect"
	"github.com/versatile-sh/shinsoku/core/filter"
	"github.com/versatile-sh/shinsoku/core/plan"
	"github.com/versatile-sh/shinsoku/port"
)

var filterOption = option{[]string{"filter", "F"}, "<selector>", "select workspace packages: name or glob (web, @acme/*), ./dir/* or {./dir}, ...name (dependents),\nname... (dependencies), ^ to leave the package itself out, [from...to] or [ref] for changed packages, ! to exclude;\nrepeat the flag to union selectors"}

const rootManifest = "package.json"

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

func filterFlag(fs *flag.FlagSet, list *[]string) {
	fs.Var(filterValue{list: list}, "filter", "")
	fs.Var(filterValue{list: list}, "F", "")
}

type changedFiles interface {
	Changed(ctx context.Context, dir, from, to string) ([]string, error)
}

func packageSelectors(raw []string) ([]filter.Selector, error) {
	sels, err := parseSelectors(raw)
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(sels, filter.Selector.TaskLevel); i >= 0 {
		return nil, badUsage(fmt.Sprintf("--filter %q selects tasks, and this command selects packages (fix: use it with run, ls, graph or query, or name packages)", sels[i].Raw))
	}
	return sels, nil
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

type selection struct {
	set   map[string]bool
	why   map[string]string
	tasks map[string]string
	w     port.Workspace
}

func (s selection) reason(step port.Step) string {
	if s.tasks != nil {
		return s.tasks[step.ID]
	}
	return s.why[step.Package]
}

func selectPackages(ctx context.Context, env Env, g port.Gate, raw []string, affected bool, stderr io.Writer) (selection, error) {
	sels, err := packageSelectors(raw)
	if err != nil {
		return selection{}, err
	}
	w, err := loadWorkspace(env)
	if err != nil {
		return selection{}, err
	}
	always := alwaysFiles(env, g)
	changes := repoChanges(ctx, env)
	var names, notes []string
	if len(sels) > 0 || !affected {
		if names, notes, err = filter.Select(w, always, sels, changes, lockedPackages(ctx, env, w)); err != nil {
			return selection{}, filterError(err)
		}
	}
	out := selection{w: w}
	if affected {
		var also []string
		if out.why, also, err = affectedPackages(ctx, w, always, env, changes, g.Future); err != nil {
			return selection{}, filterError(err)
		}
		notes = append(notes, also...)
		if len(sels) > 0 {
			keep := map[string]bool{}
			for _, n := range names {
				keep[n] = true
			}
			maps.DeleteFunc(out.why, func(n string, _ string) bool { return !keep[n] })
		}
	}
	for _, n := range notes {
		fmt.Fprintln(stderr, "shinsoku: "+n)
	}
	out.set = map[string]bool{}
	if affected {
		for n := range out.why {
			out.set[n] = true
		}
		return out, nil
	}
	for _, n := range names {
		out.set[n] = true
	}
	return out, nil
}

func alwaysFiles(env Env, g port.Gate) []string {
	return slices.Concat(affect.DefaultAlways, formatFiles(env), []string{rootManifest}, g.Always)
}

func filterError(err error) error {
	var syn filter.SyntaxError
	if errors.As(err, &syn) {
		return badUsage(err.Error())
	}
	return err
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

func scopeFiltered(ctx context.Context, env Env, g port.Gate, cfg port.Config, o runOptions, stderr io.Writer) (port.Gate, map[string]string, error) {
	if len(o.filters) == 0 && !o.affected {
		scoped, err := scope(g, cfg, o)
		return scoped, nil, err
	}
	keep, sel, err := filteredTasks(ctx, env, g, o.filters, o.affected, stderr)
	if err != nil {
		return port.Gate{}, nil, err
	}
	var entries []string
	if len(o.tasks) == 0 {
		entries = keep
	} else {
		for _, t := range o.tasks {
			if err := knownTask(g, cfg, t); err != nil {
				return port.Gate{}, nil, err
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
		return g, nil, nil
	}
	var scoped port.Gate
	if o.only {
		scoped, err = plan.Only(g, entries)
	} else {
		scoped, err = plan.Select(g, entries)
	}
	if err != nil || !o.affected {
		return scoped, nil, err
	}
	return scoped, affectedReasons(scoped, sel), nil
}

func filteredTasks(ctx context.Context, env Env, g port.Gate, raw []string, affected bool, stderr io.Writer) ([]string, selection, error) {
	sels, err := parseSelectors(raw)
	if err != nil {
		return nil, selection{}, err
	}
	if affected && g.Future.AffectedUsingTaskInputs {
		return affectedTasks(ctx, env, g, raw, stderr)
	}
	if !taskLevel(sels) && !(g.Future.FilterUsingTasks && len(sels) > 0) {
		sel, err := selectPackages(ctx, env, g, raw, affected, stderr)
		return inPackages(g, sel.set), sel, err
	}
	ids, err := selectTasks(ctx, env, g, sels, stderr)
	if err != nil || !affected {
		return ids, selection{}, err
	}
	sel, err := selectPackages(ctx, env, g, nil, true, stderr)
	if err != nil {
		return nil, selection{}, err
	}
	byID := map[string]string{}
	for _, s := range g.Steps {
		byID[s.ID] = s.Package
	}
	return slices.DeleteFunc(ids, func(id string) bool { return !sel.set[byID[id]] }), sel, nil
}

func affectedTasks(ctx context.Context, env Env, g port.Gate, raw []string, stderr io.Writer) ([]string, selection, error) {
	chosen, sel, err := filteredTasks(ctx, env, g, raw, false, stderr)
	if err != nil {
		return nil, selection{}, err
	}
	w, err := loadWorkspace(env)
	if err != nil {
		return nil, selection{}, err
	}
	aff, err := affectedIn(ctx, w, alwaysFiles(env, g), env, repoChanges(ctx, env), false, g.Future)
	if err != nil {
		return nil, selection{}, filterError(err)
	}
	for _, n := range aff.notes {
		fmt.Fprintln(stderr, "shinsoku: "+n)
	}
	why := map[string]string{}
	if aff.shallow {
		for _, s := range g.Steps {
			why[s.ID] = "shallow clone: the history needed to compare is missing"
		}
	} else if why, err = touchedTasks(ctx, env, g, aff.files, aff.locked); err != nil {
		return nil, selection{}, err
	}
	sel.tasks = map[string]string{}
	var out []string
	for _, id := range chosen {
		if why[id] != "" {
			out = append(out, id)
			sel.tasks[id] = why[id]
		}
	}
	return out, sel, nil
}

func affectedReasons(g port.Gate, sel selection) map[string]string {
	out := map[string]string{}
	for _, s := range g.Steps {
		if why, ok := sel.tasks[s.ID]; ok {
			out[s.ID] = why
		} else if why, ok := sel.why[s.Package]; ok && s.Package != "" && sel.tasks == nil {
			out[s.ID] = why
		} else {
			out[s.ID] = "needed by an affected task"
		}
	}
	return out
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
