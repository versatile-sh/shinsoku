package filter

import (
	"slices"

	"github.com/versatile-sh/shinsoku/core/affect"
	"github.com/versatile-sh/shinsoku/port"
)

// The kinds of Reason.
const (
	ReasonGlobal     = "global"
	ReasonFile       = "file"
	ReasonLockfile   = "lockfile"
	ReasonDependency = "dependency"
	ReasonShallow    = "shallow"
)

// Reason is one cause of a package being affected: a global File, one of its own Files, its Detail from the lockfile,
// or a changed dependency Package reached along Path, the chain of workspace edges from the affected package to it.
type Reason struct {
	Kind    string   `json:"kind"`
	File    string   `json:"file,omitempty"`
	Package string   `json:"package,omitempty"`
	Path    []string `json:"path,omitempty"`
	Detail  string   `json:"detail,omitempty"`
}

// Reasons says, for each package of names, every cause that makes it affected, in a stable order: the global files that
// changed, else its own changed files, its lockfile reason and each changed dependency with the shortest edge chain to it.
func Reasons(w port.Workspace, always, files []string, locked map[string]string, names []string) (map[string][]Reason, error) {
	return reasons(w, always, files, locked, names, true)
}

func reasons(w port.Workspace, always, files []string, locked map[string]string, names []string, withPath bool) (map[string][]Reason, error) {
	global, err := affect.Compile(always)
	if err != nil {
		return nil, err
	}
	var globals []Reason
	own := map[string][]string{}
	for _, f := range files {
		if ok, _ := global.Match(f); ok {
			globals = append(globals, Reason{Kind: ReasonGlobal, File: f})
			continue
		}
		if p, ok := owner(w, f); ok {
			own[p] = append(own[p], f)
		}
	}
	out := map[string][]Reason{}
	if len(globals) > 0 {
		for _, n := range names {
			out[n] = slices.Clone(globals)
		}
		return out, nil
	}
	deps := map[string][]string{}
	for _, p := range w.Packages {
		deps[p.Name] = p.Deps
	}
	changed := func(n string) bool {
		_, ok := locked[n]
		return ok || len(own[n]) > 0
	}
	for _, n := range names {
		var rs []Reason
		for _, f := range own[n] {
			rs = append(rs, Reason{Kind: ReasonFile, File: f})
		}
		if why, ok := locked[n]; ok {
			rs = append(rs, Reason{Kind: ReasonLockfile, Detail: why})
		}
		parent, queue := map[string]string{n: ""}, []string{n}
		var hit []string
		for len(queue) > 0 {
			for _, d := range deps[queue[0]] {
				if _, seen := parent[d]; seen {
					continue
				}
				parent[d] = queue[0]
				queue = append(queue, d)
				if changed(d) {
					hit = append(hit, d)
				}
			}
			queue = queue[1:]
		}
		slices.Sort(hit)
		for _, d := range hit {
			if !withPath {
				rs = append(rs, Reason{Kind: ReasonDependency, Package: d})
				continue
			}
			var path []string
			for at := d; at != ""; at = parent[at] {
				path = append(path, at)
			}
			slices.Reverse(path)
			rs = append(rs, Reason{Kind: ReasonDependency, Package: d, Path: path})
		}
		out[n] = rs
	}
	return out, nil
}
