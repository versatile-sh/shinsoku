package app

import (
	"context"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/core/affect"
	"github.com/versatile-sh/shinsoku/gitrepo"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/prune"
)

func ignoredFunc(ctx context.Context, env Env) func([]string) ([]string, error) {
	ig, ok := env.Registry.Repo.(interface {
		IgnoredTree(ctx context.Context, dir string) ([]string, error)
	})
	if !ok {
		return nil
	}
	return func(rels []string) ([]string, error) {
		tree, err := ig.IgnoredTree(ctx, env.Dir)
		if err != nil {
			return nil, err
		}
		return ignoredBy(tree, rels), nil
	}
}

func ignoredBy(tree, rels []string) []string {
	set := make(map[string]bool, len(tree))
	for _, t := range tree {
		set[t] = true
	}
	var out []string
	for _, rel := range rels {
		if set[rel] || ignoredDir(set, rel) {
			out = append(out, rel)
		}
	}
	return out
}

func ignoredDir(set map[string]bool, rel string) bool {
	for i := range len(rel) {
		if rel[i] == '/' && set[rel[:i+1]] {
			return true
		}
	}
	return false
}

func jsTargets(ctx context.Context, env Env, gate func() (port.Gate, error), patterns, filters []string, stderr io.Writer) (bool, []string, error) {
	w, ok, err := env.Registry.Workspace.Workspace(env.Dir)
	if !ok || err != nil {
		if err != nil && len(patterns) > 0 && !slices.ContainsFunc(patterns, goPattern) {
			return false, nil, err
		}
		return false, nil, nil
	}
	names := map[string]bool{}
	for _, p := range w.Packages {
		names[p.Name] = true
	}
	named := 0
	for _, p := range patterns {
		if names[p] {
			named++
		}
	}
	goRoot := exists(filepath.Join(env.Dir, "go.mod")) || exists(filepath.Join(env.Dir, "go.work"))
	switch {
	case named > 0 && named < len(patterns):
		return false, nil, badUsage("prune takes either workspace package names or Go package patterns, not both (fix: run prune once for each)")
	case named == 0 && len(patterns) > 0 && !goRoot && !slices.ContainsFunc(patterns, goPattern):
		return false, nil, badUsage(fmt.Sprintf("no workspace package is named %s (fix: name a package that shinsoku ls --packages lists)", strings.Join(patterns, ", ")))
	case named == 0 && len(patterns) > 0:
		return false, nil, nil
	case len(patterns) == 0 && goRoot:
		return false, nil, nil
	}
	targets := slices.Clone(patterns)
	if len(filters) > 0 {
		g, err := gate()
		if err != nil {
			return false, nil, err
		}
		sel, err := selectPackages(ctx, env, g, filters, false, stderr)
		if err != nil {
			return false, nil, err
		}
		targets = append(targets, slices.Sorted(maps.Keys(sel.set))...)
	}
	if len(targets) == 0 {
		return false, nil, badUsage("--filter selected no package (fix: loosen the selectors)")
	}
	return true, slices.Compact(slices.Sorted(slices.Values(targets))), nil
}

func inGitRepo(dir string) bool {
	for {
		if exists(filepath.Join(dir, ".git")) {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

func goPattern(p string) bool {
	return strings.HasPrefix(p, ".") || strings.HasPrefix(p, "/") || strings.Contains(p, "...")
}

func pruneJS(o prune.JSOptions, out string, stdout io.Writer) error {
	res, err := prune.PruneJS(o)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "pruned %s (%s) and %s into %s\n", plural(len(res.Packages), "workspace package"), strings.Join(res.Packages, ", "), res.Lockfile, out)
	if o.Docker {
		fmt.Fprintf(stdout, "%s/%s holds %s for the install, %s/%s the whole tree\n", out, prune.JSONDir, plural(len(res.JSON), "file"), out, prune.FullDir)
	}
	return nil
}

func withGlobalFiles(ctx context.Context, env Env, g port.Gate) ([]string, error) {
	files := formatFiles(env)
	if !g.Future.PruneIncludesGlobalFiles {
		return files, nil
	}
	globs := slices.Concat(g.Always, slices.DeleteFunc(slices.Clone(g.Inputs), func(s string) bool { return strings.HasPrefix(s, "!") }))
	if len(globs) == 0 {
		return files, nil
	}
	pats, err := affect.Compile(globs)
	if err != nil {
		return nil, err
	}
	tracked, err := gitrepo.Repo{}.TrackedFiles(ctx, env.Dir)
	if err != nil {
		return nil, fmt.Errorf("futureFlags.pruneIncludesGlobalFiles copies the global files git tracks: %w", err)
	}
	for _, f := range tracked {
		if ok, _ := pats.Match(f); ok && !slices.Contains(files, f) {
			files = append(files, f)
		}
	}
	return files, nil
}
