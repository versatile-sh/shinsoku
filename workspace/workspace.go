// Package workspace reads a JS workspace (npm, pnpm, yarn or bun): its package manager, its packages and the
// dependencies between them, with the rules a package manager uses to link a workspace package.
package workspace

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/versatile-sh/shinsoku/core/affect"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/workspace/semver"
)

// Managers that run the scripts of a workspace; Berry is yarn 2 or later.
const (
	NPM   = "npm"
	PNPM  = "pnpm"
	Yarn  = "yarn"
	Berry = "berry"
	Bun   = "bun"
)

// Reader is the port.WorkspaceReader of the files on disk.
type Reader struct{}

// Workspace implements port.WorkspaceReader.
func (Reader) Workspace(root string) (port.Workspace, bool, error) { return Load(root) }

type manifest struct {
	Name       string          `json:"name"`
	Version    string          `json:"version"`
	Manager    string          `json:"packageManager"`
	DevEngines json.RawMessage `json:"devEngines"`
	Workspaces json.RawMessage `json:"workspaces"`
	Scripts    map[string]any  `json:"scripts"`
	Deps       map[string]any  `json:"dependencies"`
	DevDeps    map[string]any  `json:"devDependencies"`
	Optional   map[string]any  `json:"optionalDependencies"`
}

// Load reads the workspace rooted at root. ok is false when root has no package.json, or one that names no
// workspace packages and no pnpm-workspace.yaml is there.
func Load(root string) (port.Workspace, bool, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return port.Workspace{}, false, err
	}
	defer r.Close()
	return load(r.FS())
}

func load(fsys iofs.FS) (port.Workspace, bool, error) {
	data, err := iofs.ReadFile(fsys, "package.json")
	if errors.Is(err, iofs.ErrNotExist) {
		return port.Workspace{}, false, nil
	}
	if err != nil {
		return port.Workspace{}, false, err
	}
	var top manifest
	if err := json.Unmarshal(data, &top); err != nil {
		return port.Workspace{}, false, fmt.Errorf("package.json: %w", err)
	}
	pnpmFile, pnpmErr := iofs.ReadFile(fsys, "pnpm-workspace.yaml")
	if pnpmErr != nil && !errors.Is(pnpmErr, iofs.ErrNotExist) {
		return port.Workspace{}, false, pnpmErr
	}
	if pnpmErr != nil && len(top.Workspaces) == 0 {
		return port.Workspace{}, false, nil
	}
	manager, err := detect(fsys, top, pnpmErr == nil)
	if err != nil {
		return port.Workspace{}, false, err
	}
	var globs []string
	link := true
	if manager == PNPM {
		if globs, link, err = pnpmConfig(fsys, pnpmFile); err != nil {
			return port.Workspace{}, false, err
		}
	} else if globs, err = workspaceGlobs(top.Workspaces); err != nil {
		return port.Workspace{}, false, err
	}
	pkgs, raw, err := packages(fsys, globs)
	if err != nil {
		return port.Workspace{}, false, err
	}
	linkDeps(pkgs, raw, link)
	if cycle := findCycle(pkgs); len(cycle) > 0 {
		return port.Workspace{}, false, fmt.Errorf("workspace packages depend on each other in a cycle: %s (fix: remove one of these dependencies)", strings.Join(cycle, " -> "))
	}
	return port.Workspace{Manager: manager, Packages: pkgs}, true, nil
}

func detect(fsys iofs.FS, top manifest, pnpmFile bool) (string, error) {
	name, version := splitManager(top.Manager)
	if name == "" {
		name, version = devEngines(top.DevEngines)
	}
	if name == "" {
		name = fromLockfile(fsys, pnpmFile)
	}
	switch name {
	case NPM, PNPM, Bun:
		return name, nil
	case Yarn:
		if major(version) >= 2 || (version == "" && exists(fsys, ".yarnrc.yml")) {
			return Berry, nil
		}
		return Yarn, nil
	case "":
		return "", errors.New(`package.json names workspace packages and no package manager (fix: add "packageManager": "npm@10.9.0", or the manager and version you use)`)
	}
	return "", fmt.Errorf("package.json names the package manager %q (fix: use npm, pnpm, yarn or bun)", name)
}

func splitManager(s string) (string, string) {
	name, version, _ := strings.Cut(strings.TrimSpace(s), "@")
	version, _, _ = strings.Cut(version, "+")
	return name, version
}

func devEngines(raw json.RawMessage) (string, string) {
	var d struct {
		PM json.RawMessage `json:"packageManager"`
	}
	if json.Unmarshal(raw, &d) != nil || len(d.PM) == 0 {
		return "", ""
	}
	type engine struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	var one engine
	if json.Unmarshal(d.PM, &one) == nil && one.Name != "" {
		return one.Name, one.Version
	}
	var list []engine
	if json.Unmarshal(d.PM, &list) == nil && len(list) > 0 {
		return list[0].Name, list[0].Version
	}
	return "", ""
}

func fromLockfile(fsys iofs.FS, pnpmFile bool) string {
	switch {
	case pnpmFile || exists(fsys, "pnpm-lock.yaml"):
		return PNPM
	case exists(fsys, "bun.lock") || exists(fsys, "bun.lockb"):
		return Bun
	case exists(fsys, "yarn.lock"):
		return Yarn
	case exists(fsys, "package-lock.json"):
		return NPM
	}
	return ""
}

func major(version string) int {
	v, err := semver.Parse(version)
	if err != nil {
		return 0
	}
	return v.Major
}

func exists(fsys iofs.FS, name string) bool {
	_, err := iofs.Stat(fsys, name)
	return err == nil
}

func workspaceGlobs(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return list, nil
	}
	var obj struct {
		Packages []string `json:"packages"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, errors.New(`package.json workspaces must be a list of globs or {"packages": [...]}`)
	}
	return obj.Packages, nil
}

func pnpmConfig(fsys iofs.FS, data []byte) ([]string, bool, error) {
	var c struct {
		Packages []string `yaml:"packages"`
		Link     any      `yaml:"linkWorkspacePackages"`
	}
	if err := yaml.Unmarshal(data, &c); err != nil {
		return nil, false, fmt.Errorf("pnpm-workspace.yaml: %w", err)
	}
	link := linkOn(fmt.Sprint(c.Link))
	if c.Link == nil {
		link = npmrcLink(fsys)
	}
	return c.Packages, link, nil
}

func linkOn(v string) bool { return v == "true" || v == "deep" }

func npmrcLink(fsys iofs.FS) bool {
	data, err := iofs.ReadFile(fsys, ".npmrc")
	if err != nil {
		return false
	}
	link := false
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if ok && strings.TrimSpace(k) == "link-workspace-packages" {
			link = linkOn(strings.TrimSpace(v))
		}
	}
	return link
}

type matcher struct {
	in, out affect.Patterns
	roots   []walkRoot
}

type walkRoot struct {
	dir   string
	depth int
}

func compile(globs []string) (matcher, error) {
	var in, out []string
	var m matcher
	for _, g := range globs {
		g = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(g), "./"), "/")
		neg := strings.HasPrefix(g, "!")
		g = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(g, "!"), "./"), "/")
		if g == "" || strings.HasPrefix(g, "/") || slices.Contains(strings.Split(g, "/"), "..") {
			return matcher{}, fmt.Errorf("workspace glob %q must be a path inside the project", g)
		}
		if neg {
			out = append(out, g, g+"/**")
			continue
		}
		in = append(in, g)
		m.roots = append(m.roots, rootOf(g))
	}
	var err error
	if m.in, err = affect.Compile(in); err != nil {
		return matcher{}, fmt.Errorf("workspace glob: %w", err)
	}
	if m.out, err = affect.Compile(out); err != nil {
		return matcher{}, fmt.Errorf("workspace glob: %w", err)
	}
	return m, nil
}

func rootOf(glob string) walkRoot {
	segs := strings.Split(glob, "/")
	for i, s := range segs {
		if strings.ContainsAny(s, "*?[") {
			r := walkRoot{dir: path.Join(segs[:i]...), depth: len(segs) - i}
			if slices.Contains(segs[i:], "**") {
				r.depth = -1
			}
			return r
		}
	}
	return walkRoot{dir: glob, depth: 0}
}

func (m matcher) match(rel string) bool {
	in, _ := m.in.Match(rel)
	if !in {
		return false
	}
	out, _ := m.out.Match(rel)
	return !out
}

func packages(fsys iofs.FS, globs []string) ([]port.Package, map[string]manifest, error) {
	m, err := compile(globs)
	if err != nil {
		return nil, nil, err
	}
	dirs := map[string]bool{}
	for _, r := range m.roots {
		walkDirs(fsys, r.dir, r.depth, func(rel string) {
			if rel != "" && m.match(rel) {
				dirs[rel] = true
			}
		})
	}
	byName := map[string]port.Package{}
	raw := map[string]manifest{}
	for _, dir := range slices.Sorted(maps.Keys(dirs)) {
		data, err := iofs.ReadFile(fsys, path.Join(dir, "package.json"))
		if err != nil {
			continue
		}
		var mf manifest
		if err := json.Unmarshal(data, &mf); err != nil {
			return nil, nil, fmt.Errorf("%s/package.json: %w", dir, err)
		}
		if mf.Name == "" {
			continue
		}
		if prev, dup := byName[mf.Name]; dup {
			return nil, nil, fmt.Errorf("two workspace packages are named %q: %s and %s (fix: rename one of them)", mf.Name, prev.Dir, dir)
		}
		byName[mf.Name] = port.Package{Name: mf.Name, Dir: dir, Version: mf.Version, Scripts: scripts(mf.Scripts)}
		raw[mf.Name] = mf
	}
	out := make([]port.Package, 0, len(byName))
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		out = append(out, byName[name])
	}
	return out, raw, nil
}

func walkDirs(fsys iofs.FS, rel string, depth int, visit func(rel string)) {
	visit(rel)
	if depth == 0 {
		return
	}
	entries, err := iofs.ReadDir(fsys, cmp.Or(rel, "."))
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "node_modules" || e.Name() == ".git" {
			continue
		}
		walkDirs(fsys, path.Join(rel, e.Name()), depth-1, visit)
	}
}

func scripts(m map[string]any) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

func linkDeps(pkgs []port.Package, raw map[string]manifest, link bool) {
	index := map[string]int{}
	for i, p := range pkgs {
		index[p.Name] = i
	}
	for i := range pkgs {
		mf := raw[pkgs[i].Name]
		specs := map[string]any{}
		for _, group := range []map[string]any{mf.DevDeps, mf.Optional, mf.Deps} {
			maps.Copy(specs, group)
		}
		deps := map[string]bool{}
		for name, spec := range specs {
			j, ok := index[name]
			text, isText := spec.(string)
			if ok && isText && name != pkgs[i].Name && Internal(text, pkgs[j].Version, link) {
				deps[name] = true
			}
		}
		pkgs[i].Deps = slices.Sorted(maps.Keys(deps))
	}
}

// Internal reports whether a dependency written as spec resolves to the workspace package of that name at version.
// link is false for pnpm without linkWorkspacePackages, where only the workspace: protocol links a package.
func Internal(spec, version string, link bool) bool {
	spec = strings.TrimSpace(spec)
	if strings.HasPrefix(spec, "workspace:") {
		return true
	}
	if !link {
		return false
	}
	if proto, _, ok := strings.Cut(spec, ":"); ok && !strings.ContainsAny(proto, "<>=^~ |") {
		return proto == "file" || proto == "link"
	}
	if spec == "" || spec == "*" {
		return true
	}
	r, err := semver.ParseRange(spec)
	if err != nil {
		return true
	}
	v, err := semver.Parse(version)
	if err != nil {
		return false
	}
	return r.Match(v)
}

func findCycle(pkgs []port.Package) []string {
	index := map[string]int{}
	for i, p := range pkgs {
		index[p.Name] = i
	}
	state := make([]int, len(pkgs))
	var stack []string
	var visit func(i int) []string
	visit = func(i int) []string {
		state[i] = 1
		stack = append(stack, pkgs[i].Name)
		for _, d := range pkgs[i].Deps {
			j := index[d]
			switch state[j] {
			case 1:
				start := slices.Index(stack, d)
				return append(slices.Clone(stack[start:]), d)
			case 0:
				if c := visit(j); c != nil {
					return c
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[i] = 2
		return nil
	}
	for i := range pkgs {
		if state[i] == 0 {
			if c := visit(i); c != nil {
				return c
			}
		}
	}
	return nil
}

// Closure returns the workspace packages name depends on, directly or not, sorted.
func Closure(w port.Workspace, name string) []string {
	return reach(w, name, func(p port.Package) []string { return p.Deps })
}

// Dependents returns the workspace packages that depend on name, directly or not, sorted.
func Dependents(w port.Workspace, name string) []string {
	up := map[string][]string{}
	for _, p := range w.Packages {
		for _, d := range p.Deps {
			up[d] = append(up[d], p.Name)
		}
	}
	return reach(w, name, func(p port.Package) []string { return up[p.Name] })
}

func reach(w port.Workspace, name string, next func(port.Package) []string) []string {
	byName := map[string]port.Package{}
	for _, p := range w.Packages {
		byName[p.Name] = p
	}
	seen := map[string]bool{}
	var walk func(n string)
	walk = func(n string) {
		for _, d := range next(byName[n]) {
			if !seen[d] {
				seen[d] = true
				walk(d)
			}
		}
	}
	walk(name)
	delete(seen, name)
	return slices.Sorted(maps.Keys(seen))
}
