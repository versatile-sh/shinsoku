package app

import (
	"context"
	"fmt"
	"io"
	"path/filepath"

	"github.com/versatile-sh/shinsoku/core/affect"
	"github.com/versatile-sh/shinsoku/core/plan"
	"github.com/versatile-sh/shinsoku/golist"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/prune"
)

var pruneCommand = command{
	name: "prune", args: "<package pattern... | workspace package...>",
	summary: "Write a copy of the repository with only what the named Go or JS workspace packages need.",
	about: "For Go package patterns the copy holds the packages, everything they import from the repository, their tests,\n" +
		"embedded and test data, the module files, the configuration and the files the inputs of the gate select. With\n" +
		"--docker, out holds deps/ (the module files alone, for a cached download layer) and full/ (the whole pruned tree).\n" +
		"For JS workspace package names the copy holds those packages, the workspace packages they depend on and the\n" +
		"lockfile cut down to them. With --docker, out holds json/ (the manifests, the workspace files and the lockfile,\n" +
		"for a cached install layer), full/ (the whole pruned tree) and the lockfile.",
	options: []option{
		{[]string{"docker"}, "", "write deps/ (Go) or json/ (JS) and full/ under the out directory instead of one tree"},
		filterOption,
		{[]string{"out-dir"}, "<dir>", "where to write; it must be empty or not exist (default out)"},
		{[]string{"production"}, "", "JS: leave out workspace packages only reached through devDependencies"},
		{[]string{"use-gitignore"}, "", "JS: skip the files git ignores (default true; --use-gitignore=false copies them)"},
		gateOption,
		cwdOption,
	},
}

func pruneCmd(ctx context.Context, env Env, args []string, stdout, stderr io.Writer) error {
	fs := flagSet(pruneCommand)
	docker := fs.Bool("docker", false, "")
	production := fs.Bool("production", false, "")
	gitignore := fs.Bool("use-gitignore", true, "")
	out := fs.String("out-dir", "out", "")
	name := fs.String("gate", "", "")
	cwd := fs.String("cwd", "", "")
	var filters []string
	filterFlag(fs, &filters)
	patterns, err := parseArgs(pruneCommand, fs, args)
	if err != nil {
		return err
	}
	if len(patterns) == 0 && len(filters) == 0 {
		return badUsage("prune needs at least one Go package pattern, for example ./cmd/server, a workspace package name, or a --filter (see shinsoku prune --help)")
	}
	if env, err = env.at(*cwd); err != nil {
		return err
	}
	gate := func() (port.Gate, error) {
		cfg, err := loadConfig(env)
		if err != nil {
			return port.Gate{}, err
		}
		return pickGate(cfg, *name)
	}
	dir := *out
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(env.Dir, dir)
	}
	ignored := ignoredFunc(ctx, env)
	js, targets, err := jsTargets(ctx, env, gate, patterns, filters, stderr)
	if err != nil {
		return err
	}
	configGate, _ := gate()
	configFiles, err := withGlobalFiles(ctx, env, configGate)
	if err != nil {
		return err
	}
	if js {
		if !*gitignore || !inGitRepo(env.Dir) {
			ignored = nil
		}
		return pruneJS(prune.JSOptions{
			Root: env.Dir, Out: filepath.Clean(dir), Targets: targets, ConfigFiles: configFiles, Ignored: ignored,
			Docker: *docker, Production: *production, Workspace: env.workspaceFiles(),
		}, *out, stdout)
	}
	if *production {
		return badUsage("--production prunes a JS workspace and the arguments name Go packages (fix: name workspace packages, or drop --production)")
	}
	g, err := gate()
	if err != nil {
		return err
	}
	if len(filters) > 0 {
		sel, err := selectPackages(ctx, env, g, filters, false, stderr)
		if err != nil {
			return err
		}
		if patterns = append(patterns, packageDirs(sel.w, sel.set)...); len(patterns) == 0 {
			return badUsage("--filter selected no package (fix: loosen the selectors)")
		}
	}
	opts := prune.Options{
		Root: env.Dir, Out: filepath.Clean(dir), ConfigFiles: configFiles, Skip: []string{".git", stateDir}, Docker: *docker,
		Tasks: []prune.Task{{ID: "prune", Dir: ".", Packages: patterns, Test: true}},
	}
	match, hasInputs, err := inputMatcher(g)
	if err != nil {
		return err
	}
	if hasInputs {
		opts.Inputs = match
	}
	opts.Ignored = ignored
	res, err := prune.Prune(ctx, golist.CLI{Environ: env.Environ}, opts)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "pruned %s of %s into %s\n", plural(len(res.Files), "file"), plural(len(res.Packages), "package"), *out)
	if *docker {
		fmt.Fprintf(stdout, "%s/%s holds %s, %s/%s the whole tree\n", *out, prune.DepsDir, plural(len(res.Deps), "module file"), *out, prune.FullDir)
	}
	return nil
}

func inputMatcher(g port.Gate) (func(string) bool, bool, error) {
	var globs []string
	for _, s := range g.Steps {
		in, err := plan.AffectInputs(s)
		if err != nil {
			return nil, false, err
		}
		globs = append(globs, in...)
	}
	if len(globs) == 0 {
		return nil, false, nil
	}
	p, err := affect.Compile(globs)
	if err != nil {
		return nil, false, err
	}
	return func(rel string) bool {
		ok, _ := p.Match(rel)
		return ok
	}, true, nil
}
