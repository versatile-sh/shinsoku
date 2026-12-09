package boundary

import (
	"path"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
)

// The kinds of Violation.
const (
	OutsidePackage       = "outside-package"
	UndeclaredDependency = "undeclared-dependency"
	TagDenied            = "tag-denied"
	TagNotAllowed        = "tag-not-allowed"
)

// Rules is the boundaries configuration: the rules of each tag, and the packages any package may import undeclared.
type Rules struct {
	Tags     map[string]TagRules
	Implicit []string
}

// TagRules restricts the dependencies and the dependents, direct or not, of every package that carries the tag.
type TagRules struct {
	Dependencies Permissions
	Dependents   Permissions
}

// Permissions name tags or package names: when HasAllow, a package matching none of Allow breaks the rule; a package
// matching any of Deny always does.
type Permissions struct {
	Allow    []string
	HasAllow bool
	Deny     []string
}

// Violation is one broken boundary of Package. Imports carry File, Line, Import and, outside the package, Target;
// tag rules carry the Other package, the Rule side, the Tag whose rule it is, the Matched tag and the edge Path.
type Violation struct {
	Kind    string   `json:"kind"`
	Package string   `json:"package"`
	File    string   `json:"file,omitempty"`
	Line    int      `json:"line,omitempty"`
	Import  string   `json:"import,omitempty"`
	Target  string   `json:"target,omitempty"`
	Tasks   []string `json:"tasks,omitempty"`
	Other   string   `json:"other,omitempty"`
	Rule    string   `json:"rule,omitempty"`
	Tag     string   `json:"tag,omitempty"`
	Matched string   `json:"matched,omitempty"`
	Path    []string `json:"path,omitempty"`
}

// Package is what the import check knows of one workspace package: its directory, every name its package.json
// declares in dependencies, devDependencies, peerDependencies or optionalDependencies, and its tsconfig path Aliases.
type Package struct {
	Name     string
	Dir      string
	Declared []string
	Aliases  []Alias
}

// Alias is one compilerOptions.paths entry of a tsconfig: Pattern, with at most one *, maps to Target, root-relative.
type Alias struct {
	Pattern string
	Target  string
}

var builtins = map[string]bool{
	"assert": true, "async_hooks": true, "buffer": true, "child_process": true, "cluster": true, "console": true, "constants": true,
	"crypto": true, "dgram": true, "diagnostics_channel": true, "dns": true, "domain": true, "events": true, "fs": true, "http": true,
	"http2": true, "https": true, "inspector": true, "module": true, "net": true, "os": true, "path": true, "perf_hooks": true,
	"process": true, "punycode": true, "querystring": true, "readline": true, "repl": true, "stream": true, "string_decoder": true,
	"sys": true, "timers": true, "tls": true, "trace_events": true, "tty": true, "url": true, "util": true, "v8": true, "vm": true,
	"wasi": true, "worker_threads": true, "zlib": true,
}

// PackageName is the package a bare specifier names: @scope/name or name, without a subpath.
func PackageName(spec string) string {
	parts := strings.SplitN(spec, "/", 3)
	if strings.HasPrefix(spec, "@") && len(parts) > 1 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

// CheckImports returns the violations of the imports of file, root-relative, in p: a relative, absolute or aliased path
// that resolves outside p.Dir, and a package p does not declare. Builtins, URLs, # imports and implicit names pass.
func CheckImports(p Package, file string, imports []Import, implicit []string) []Violation {
	var out []Violation
	for _, im := range imports {
		if im.Ignored || im.Spec == "" {
			continue
		}
		v := Violation{Package: p.Name, File: file, Line: im.Line, Import: im.Spec}
		target, isPath := resolve(p, file, im.Spec)
		switch {
		case isPath:
			if p.Dir != "" && target != p.Dir && !strings.HasPrefix(target, p.Dir+"/") {
				v.Kind, v.Target = OutsidePackage, target
				out = append(out, v)
			}
		case strings.Contains(im.Spec, ":") || strings.HasPrefix(im.Spec, "#"):
		default:
			name := PackageName(im.Spec)
			if builtins[name] || slices.Contains(p.Declared, name) || slices.Contains(implicit, name) || name == p.Name {
				continue
			}
			if im.Type && slices.Contains(p.Declared, typesPackage(name)) {
				continue
			}
			v.Kind, v.Other = UndeclaredDependency, name
			out = append(out, v)
		}
	}
	return out
}

func typesPackage(name string) string {
	if scope, rest, ok := strings.Cut(strings.TrimPrefix(name, "@"), "/"); ok && strings.HasPrefix(name, "@") {
		return "@types/" + scope + "__" + rest
	}
	return "@types/" + name
}

func resolve(p Package, file, spec string) (string, bool) {
	switch {
	case spec == "." || spec == ".." || strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../"):
		return path.Join(path.Dir(file), spec), true
	case strings.HasPrefix(spec, "/"):
		return path.Clean(strings.TrimPrefix(spec, "/")), true
	}
	target, longest := "", -1
	for _, a := range p.Aliases {
		before, after, star := strings.Cut(a.Pattern, "*")
		switch {
		case !star && spec == a.Pattern:
			return path.Clean(a.Target), true
		case star && len(before) > longest && strings.HasPrefix(spec, before) && strings.HasSuffix(spec, after) && len(spec) >= len(before)+len(after):
			target, longest = path.Clean(strings.Replace(a.Target, "*", spec[len(before):len(spec)-len(after)], 1)), len(before)
		}
	}
	return target, longest >= 0
}

// CheckTags returns the tag rules broken in w: for each package with a tag that has rules, every dependency, and every
// dependent, direct or not, that matches a denied tag or name, or matches no allowed one, with the shortest edge path.
func CheckTags(w port.Workspace, tags map[string][]string, rules Rules) []Violation {
	down, up := map[string][]string{}, map[string][]string{}
	for _, p := range w.Packages {
		down[p.Name] = p.Deps
		for _, d := range p.Deps {
			up[d] = append(up[d], p.Name)
		}
	}
	var out []Violation
	for _, p := range w.Packages {
		for _, tag := range tags[p.Name] {
			r, ok := rules.Tags[tag]
			if !ok {
				continue
			}
			for _, side := range []struct {
				name  string
				perm  Permissions
				edges map[string][]string
			}{{"dependencies", r.Dependencies, down}, {"dependents", r.Dependents, up}} {
				for _, reach := range reachable(p.Name, side.edges) {
					v, broken := judge(side.perm, reach.name, tags[reach.name])
					if !broken {
						continue
					}
					v.Package, v.Other, v.Rule, v.Tag = p.Name, reach.name, side.name, tag
					v.Path = reach.path
					if side.name == "dependents" {
						v.Path = slices.Clone(reach.path)
						slices.Reverse(v.Path)
					}
					out = append(out, v)
				}
			}
		}
	}
	return out
}

func judge(perm Permissions, name string, tags []string) (Violation, bool) {
	matches := func(list []string) string {
		if slices.Contains(list, name) {
			return name
		}
		for _, t := range tags {
			if slices.Contains(list, t) {
				return t
			}
		}
		return ""
	}
	if m := matches(perm.Deny); m != "" {
		return Violation{Kind: TagDenied, Matched: m}, true
	}
	if perm.HasAllow && matches(perm.Allow) == "" {
		return Violation{Kind: TagNotAllowed}, true
	}
	return Violation{}, false
}

type reached struct {
	name string
	path []string
}

func reachable(from string, edges map[string][]string) []reached {
	parent, queue := map[string]string{from: ""}, []string{from}
	var out []reached
	for len(queue) > 0 {
		at := queue[0]
		queue = queue[1:]
		for _, n := range edges[at] {
			if _, seen := parent[n]; seen {
				continue
			}
			parent[n] = at
			queue = append(queue, n)
			var p []string
			for x := n; x != ""; x = parent[x] {
				p = append(p, x)
			}
			slices.Reverse(p)
			out = append(out, reached{name: n, path: p})
		}
	}
	slices.SortFunc(out, func(a, b reached) int { return strings.Compare(a.name, b.name) })
	return out
}
