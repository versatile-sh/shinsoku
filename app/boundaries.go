package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/config/jsonfile"
	"github.com/versatile-sh/shinsoku/core/affect"
	"github.com/versatile-sh/shinsoku/core/boundary"
	"github.com/versatile-sh/shinsoku/core/plan"
	"github.com/versatile-sh/shinsoku/gitrepo"
	"github.com/versatile-sh/shinsoku/port"
)

// BoundariesSchema is the version of the JSON that shinsoku boundaries prints; a field is only ever added under one version.
const BoundariesSchema = 1

var boundariesCommand = command{
	name: "boundaries", summary: "Check the workspace boundaries: imports that leave their package, undeclared dependencies, and tag rules.",
	about: "Every .js, .jsx, .ts, .tsx, .mjs, .cjs, .mts and .cts file of each workspace package that git tracks or does not ignore is read.\n" +
		"An import that resolves outside its package, and a package the package.json does not declare, are violations;\n" +
		"// @boundaries-ignore on the line before an import skips it. Tags come from each package turbo.json, and\n" +
		"the boundaries rules from the root shinsoku.json or turbo.json. Exit 0: no violation; 1: violations; 2: usage or configuration error.",
	options: []option{
		{[]string{"json"}, "", "print the stable JSON (schema 1) instead of one line per violation"},
		filterOption,
		gateOption,
		cwdOption,
	},
}

var sourceExts = []string{".ts", ".tsx", ".js", ".jsx", ".mts", ".cts", ".mjs", ".cjs"}

type boundariesDoc struct {
	Schema     int                  `json:"schema"`
	Files      int                  `json:"files"`
	Packages   int                  `json:"packages"`
	Violations []boundary.Violation `json:"violations"`
}

func boundariesCmd(ctx context.Context, env Env, args []string, stdout, stderr io.Writer) error {
	fs := flagSet(boundariesCommand)
	asJSON := fs.Bool("json", false, "")
	name := fs.String("gate", "", "")
	cwd := fs.String("cwd", "", "")
	var filters []string
	filterFlag(fs, &filters)
	positional, err := parseArgs(boundariesCommand, fs, args)
	if err != nil {
		return err
	}
	if len(positional) > 0 {
		return badUsage("boundaries takes no arguments (see shinsoku boundaries --help)")
	}
	if env, err = env.at(*cwd); err != nil {
		return err
	}
	cfg, err := loadConfig(env)
	if err != nil {
		return err
	}
	g, err := pickGate(cfg, *name)
	if err != nil {
		return err
	}
	w, ok, err := env.Registry.Workspace.Workspace(env.Dir)
	if err != nil {
		return err
	}
	if !ok {
		return badUsage(fmt.Sprintf("boundaries checks the packages of a JS workspace and %s holds none (fix: run from the workspace root)", env.Dir))
	}
	chosen := map[string]bool{}
	for _, p := range w.Packages {
		chosen[p.Name] = true
	}
	if len(filters) > 0 {
		sel, err := selectPackages(ctx, env, g, filters, false, stderr)
		if err != nil {
			return err
		}
		chosen = sel.set
	}
	rules, err := rootRules(env)
	if err != nil {
		return err
	}
	doc, err := checkBoundaries(ctx, env, g, w, chosen, rules)
	if err != nil {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(doc); err != nil {
			return err
		}
	} else {
		printBoundaries(stdout, doc)
	}
	if len(doc.Violations) > 0 {
		return errFailed
	}
	return nil
}

func rootRules(env Env) (boundary.Rules, error) {
	found := present(env, env.Registry.Formats)
	if len(found) == 0 {
		found = present(env, env.Registry.Fallbacks)
	}
	if len(found) == 0 {
		return boundary.Rules{}, nil
	}
	name := found[0].File()
	if jsonConfig(name) {
		return rulesOf(env, name)
	}
	for _, f := range present(env, env.Registry.Fallbacks) {
		r, err := rulesOf(env, f.File())
		if err != nil {
			return boundary.Rules{}, err
		}
		if len(r.Tags) > 0 || len(r.Implicit) > 0 {
			return boundary.Rules{}, badUsage(fmt.Sprintf("%s declares boundaries, but shinsoku reads %s, which cannot declare them (fix: move the configuration to shinsoku.json)", f.File(), name))
		}
	}
	return boundary.Rules{}, nil
}

func jsonConfig(name string) bool {
	return strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".jsonc")
}

func rulesOf(env Env, name string) (boundary.Rules, error) {
	data, err := os.ReadFile(env.file(name))
	if errors.Is(err, iofs.ErrNotExist) {
		return boundary.Rules{}, nil
	}
	if err != nil {
		return boundary.Rules{}, err
	}
	r, err := jsonfile.Boundaries(data)
	if err != nil {
		return boundary.Rules{}, fmt.Errorf("%s: %w", name, err)
	}
	return r, nil
}

func checkBoundaries(ctx context.Context, env Env, g port.Gate, w port.Workspace, chosen map[string]bool, rules boundary.Rules) (boundariesDoc, error) {
	doc := boundariesDoc{Schema: BoundariesSchema, Violations: []boundary.Violation{}}
	tags := map[string][]string{}
	for _, p := range w.Packages {
		t, err := packageTags(env, p)
		if err != nil {
			return doc, err
		}
		tags[p.Name] = t
	}
	files, err := sourceFiles(ctx, env, w)
	if err != nil {
		return doc, err
	}
	for _, p := range w.Packages {
		if !chosen[p.Name] {
			continue
		}
		doc.Packages++
		bp, err := importer(env, p)
		if err != nil {
			return doc, err
		}
		for _, f := range files[p.Name] {
			src, err := os.ReadFile(filepath.Join(env.Dir, filepath.FromSlash(f)))
			if errors.Is(err, iofs.ErrNotExist) {
				continue
			}
			if err != nil {
				return doc, err
			}
			doc.Files++
			for _, v := range boundary.CheckImports(bp, f, boundary.Scan(src), rules.Implicit) {
				if v.Kind == boundary.OutsidePackage {
					v.Target = existing(env, v.Target)
					if v.Tasks, err = unhashedBy(g, p.Name, v.Target); err != nil {
						return doc, err
					}
				}
				doc.Violations = append(doc.Violations, v)
			}
		}
	}
	for _, v := range boundary.CheckTags(w, tags, rules) {
		if chosen[v.Package] {
			v.File = packageFile(env, w, v.Package)
			doc.Violations = append(doc.Violations, v)
		}
	}
	return doc, nil
}

func packageFile(env Env, w port.Workspace, name string) string {
	for _, p := range w.Packages {
		if p.Name != name {
			continue
		}
		for _, f := range packageFileNames {
			rel := path.Join(p.Dir, f)
			if _, err := os.Stat(filepath.Join(env.Dir, filepath.FromSlash(rel))); err == nil {
				return rel
			}
		}
	}
	return ""
}

func packageTags(env Env, p port.Package) ([]string, error) {
	rel := packageFile(env, port.Workspace{Packages: []port.Package{p}}, p.Name)
	if rel == "" {
		return nil, nil
	}
	data, err := os.ReadFile(filepath.Join(env.Dir, filepath.FromSlash(rel)))
	if err != nil {
		return nil, err
	}
	tags, err := jsonfile.PackageTags(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	return tags, nil
}

type declaredDeps struct {
	Deps     map[string]any `json:"dependencies"`
	Dev      map[string]any `json:"devDependencies"`
	Peer     map[string]any `json:"peerDependencies"`
	Optional map[string]any `json:"optionalDependencies"`
}

type tsconfig struct {
	CompilerOptions struct {
		BaseURL string              `json:"baseUrl"`
		Paths   map[string][]string `json:"paths"`
	} `json:"compilerOptions"`
}

func importer(env Env, p port.Package) (boundary.Package, error) {
	out := boundary.Package{Name: p.Name, Dir: strings.Trim(p.Dir, "/")}
	manifest := path.Join(out.Dir, "package.json")
	data, err := os.ReadFile(filepath.Join(env.Dir, filepath.FromSlash(manifest)))
	if err != nil {
		return out, err
	}
	var d declaredDeps
	if err := json.Unmarshal(data, &d); err != nil {
		return out, fmt.Errorf("%s: %w", manifest, err)
	}
	for _, m := range []map[string]any{d.Deps, d.Dev, d.Peer, d.Optional} {
		out.Declared = append(out.Declared, slices.Collect(maps.Keys(m))...)
	}
	slices.Sort(out.Declared)
	out.Declared = slices.Compact(out.Declared)
	rel := path.Join(out.Dir, "tsconfig.json")
	data, err = os.ReadFile(filepath.Join(env.Dir, filepath.FromSlash(rel)))
	if errors.Is(err, iofs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	var ts tsconfig
	clean, err := jsonfile.JSONC(data)
	if err == nil {
		err = json.Unmarshal(clean, &ts)
	}
	if err != nil {
		return out, fmt.Errorf("%s: %w", rel, err)
	}
	base := path.Join(out.Dir, ts.CompilerOptions.BaseURL)
	for _, pattern := range slices.Sorted(maps.Keys(ts.CompilerOptions.Paths)) {
		if targets := ts.CompilerOptions.Paths[pattern]; len(targets) > 0 {
			out.Aliases = append(out.Aliases, boundary.Alias{Pattern: pattern, Target: path.Join(base, targets[0])})
		}
	}
	return out, nil
}

func sourceFiles(ctx context.Context, env Env, w port.Workspace) (map[string][]string, error) {
	all, err := gitrepo.Repo{}.WorktreeFiles(ctx, env.Dir, ".")
	if err != nil {
		return nil, fmt.Errorf("boundaries lists the files git tracks or does not ignore: %w", err)
	}
	out := map[string][]string{}
	for _, f := range all {
		if !slices.Contains(sourceExts, path.Ext(f)) || slices.Contains(strings.Split(f, "/"), "node_modules") {
			continue
		}
		if p, ok := ownerOf(w, f); ok {
			out[p] = append(out[p], f)
		}
	}
	for _, files := range out {
		slices.Sort(files)
	}
	return out, nil
}

func ownerOf(w port.Workspace, file string) (string, bool) {
	best, name := -1, ""
	for _, p := range w.Packages {
		dir := strings.Trim(p.Dir, "/")
		if (dir == "" || strings.HasPrefix(file, dir+"/")) && len(dir) > best {
			best, name = len(dir), p.Name
		}
	}
	return name, best >= 0
}

func existing(env Env, target string) string {
	candidates := []string{target}
	for _, ext := range sourceExts {
		candidates = append(candidates, target+ext)
	}
	for _, ext := range sourceExts {
		candidates = append(candidates, path.Join(target, "index"+ext))
	}
	for _, c := range candidates {
		if info, err := os.Stat(filepath.Join(env.Dir, filepath.FromSlash(c))); err == nil && !info.IsDir() {
			return c
		}
	}
	return target
}

func unhashedBy(g port.Gate, pkg, target string) ([]string, error) {
	var out []string
	for _, s := range g.Steps {
		if s.Package != pkg || s.NoCache || s.Persistent {
			continue
		}
		globs, err := plan.AffectInputs(s)
		if err != nil {
			return nil, fmt.Errorf("task %s: %w", s.ID, err)
		}
		set, err := affect.Compile(globs)
		if err != nil {
			return nil, fmt.Errorf("task %s: %w", s.ID, err)
		}
		if ok, _ := set.Match(target); !ok {
			out = append(out, s.ID)
		}
	}
	return out, nil
}

func printBoundaries(w io.Writer, doc boundariesDoc) {
	for _, v := range doc.Violations {
		where := v.File
		if v.Line > 0 {
			where = fmt.Sprintf("%s:%d", v.File, v.Line)
		}
		if where == "" {
			where = v.Package
		}
		fmt.Fprintf(w, "%s: %s\n", where, violationText(v))
	}
	if len(doc.Violations) == 0 {
		fmt.Fprintf(w, "no boundary violations: %s in %s checked\n", plural(doc.Files, "file"), plural(doc.Packages, "package"))
		return
	}
	fmt.Fprintf(w, "%s: %s in %s checked\n", plural(len(doc.Violations), "boundary violation"), plural(doc.Files, "file"), plural(doc.Packages, "package"))
}

func violationText(v boundary.Violation) string {
	switch v.Kind {
	case boundary.OutsidePackage:
		text := fmt.Sprintf("%s imports %q, which leaves the package: it resolves to %s", v.Package, v.Import, v.Target)
		if len(v.Tasks) > 0 {
			text += fmt.Sprintf(", which the inputs of %s do not hash, so a change there does not rerun them", strings.Join(v.Tasks, ", "))
		}
		return text + " (fix: import it through its package and declare that package)"
	case boundary.UndeclaredDependency:
		return fmt.Sprintf("%s imports %q, and package %s is not a dependency in its package.json (fix: add it to dependencies or devDependencies)", v.Package, v.Import, v.Other)
	case boundary.TagDenied:
		return fmt.Sprintf("%s (tag %s) has %s %s (%s), and its %s %s is denied for the %s of %s", v.Package, v.Tag, singular(v.Rule), v.Other, strings.Join(v.Path, " -> "), matchedWhat(v), v.Matched, v.Rule, v.Tag)
	case boundary.TagNotAllowed:
		return fmt.Sprintf("%s (tag %s) has %s %s (%s), which carries no tag the %s of %s allow", v.Package, v.Tag, singular(v.Rule), v.Other, strings.Join(v.Path, " -> "), v.Rule, v.Tag)
	}
	return v.Kind
}

func singular(rule string) string {
	if rule == "dependents" {
		return "dependent"
	}
	return "dependency"
}

func matchedWhat(v boundary.Violation) string {
	if v.Matched == v.Other {
		return "name"
	}
	return "tag"
}
