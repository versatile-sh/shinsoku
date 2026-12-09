package lockfile

import (
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
)

// ErrNoLockfile reports a workspace root that holds no lockfile of its package manager.
var ErrNoLockfile = errors.New("no lockfile")

// Pruned is a lockfile cut down to part of a workspace: its name, its bytes, the rewritten package.json of kept packages
// (by directory) and root files (by path), and for pnpm the patch files the kept packages still use.
type Pruned struct {
	Name      string
	Data      []byte
	Manifests map[string][]byte
	Root      map[string][]byte
	Patches   []string
}

type selection struct {
	dirs   map[string]bool
	drop   map[string]map[string]bool
	keys   map[string]bool
	descs  map[string]bool
	pinned map[string]bool
}

var depGroups = []string{"dependencies", "devDependencies", "optionalDependencies", "peerDependencies"}

// Prune cuts the lockfile at the root of fsys down to the root package and the workspace packages keep names. A
// reference from a kept package to a workspace package left out is dropped from the lockfile and the manifest.
func Prune(fsys iofs.FS, manager string, w port.Workspace, keep []string) (Pruned, error) {
	data, format, err := readLock(fsys, manager)
	if err != nil {
		return Pruned{}, err
	}
	if data == nil {
		return Pruned{}, fmt.Errorf("%w for %s at the workspace root (fix: run the package manager's install to write one)", ErrNoLockfile, manager)
	}
	g, err := parseAs(format, data)
	if err != nil {
		return Pruned{}, err
	}
	s, err := selectFor(fsys, g, w, keep)
	if err != nil {
		return Pruned{}, err
	}
	var out []byte
	root := map[string][]byte{}
	var patches []string
	switch format {
	case kindNPM:
		out, err = pruneNPM(data, s)
	case kindPNPM:
		var p pnpmPatches
		out, p, err = prunePNPM(data, s, patchUsed(g, s))
		if err == nil {
			err = dropPNPMPatches(fsys, p.dropped, root)
		}
		if err == nil {
			patches, err = pnpmPatchFiles(fsys, p.kept)
		}
	case kindYarn:
		if s.pinned, err = yarnResolutions(fsys); err == nil {
			out, err = pruneYarn(data, s, false)
		}
	case kindBerry:
		out, err = pruneYarn(data, s, true)
	case kindBun:
		out, err = pruneBun(data, s)
	}
	if err != nil {
		return Pruned{}, fmt.Errorf("%s: %w", lockName(format), err)
	}
	manifests, err := dropManifestRefs(fsys, s)
	if err != nil {
		return Pruned{}, err
	}
	return Pruned{Name: lockName(format), Data: out, Manifests: manifests, Root: root, Patches: patches}, nil
}

func yarnResolutions(fsys iofs.FS) (map[string]bool, error) {
	data, err := iofs.ReadFile(fsys, "package.json")
	if err != nil {
		return nil, err
	}
	var mf struct {
		Resolutions map[string]string `json:"resolutions"`
	}
	if err := json.Unmarshal(data, &mf); err != nil {
		return nil, fmt.Errorf("package.json: %w", err)
	}
	out := map[string]bool{}
	for pattern, spec := range mf.Resolutions {
		parts := strings.Split(pattern, "/")
		name := parts[len(parts)-1]
		if len(parts) > 1 && strings.HasPrefix(parts[len(parts)-2], "@") {
			name = parts[len(parts)-2] + "/" + name
		}
		out[name+"@"+spec] = true
	}
	return out, nil
}

func patchUsed(g *parsed, s selection) func(key string) bool {
	return func(key string) bool {
		name, spec := splitNameVersion(unquoteScalar(key))
		for k := range s.keys {
			e := g.entries[k]
			if e.name == name && (spec == "" || e.version == spec || satisfies(e.version, spec)) {
				return true
			}
		}
		return false
	}
}

func dropPNPMPatches(fsys iofs.FS, dropped map[string]bool, root map[string][]byte) error {
	if len(dropped) == 0 {
		return nil
	}
	if data, err := iofs.ReadFile(fsys, "package.json"); err == nil {
		edited, changed, err := dropNestedJSON(data, []string{"pnpm", "patchedDependencies"}, dropped)
		if err != nil {
			return fmt.Errorf("package.json: %w", err)
		}
		if changed {
			root["package.json"] = append(edited, '\n')
		}
	}
	data, err := iofs.ReadFile(fsys, pnpmWorkspaceFile)
	if errors.Is(err, iofs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", pnpmWorkspaceFile, err)
	}
	head, kids, tail := segment(splitLines(data), func(ln string) bool { return lineIndent(ln) == 0 && !strings.HasPrefix(ln, "#") })
	changed := false
	var kept []kid
	for _, k := range kids {
		if k.key == "patchedDependencies" {
			pre, entries, rest := segment(k.body[1:], func(ln string) bool { return lineIndent(ln) == 2 })
			var use []kid
			for _, e := range entries {
				if dropped[unquoteScalar(e.key)] {
					changed = true
					continue
				}
				use = append(use, e)
			}
			if len(use) == 0 {
				continue
			}
			var b strings.Builder
			writeLines(&b, k.body[:1])
			writeLines(&b, pre)
			emitKids(&b, entries, use)
			writeLines(&b, rest)
			k.body = splitLines([]byte(b.String()))
		}
		kept = append(kept, k)
	}
	if !changed {
		return nil
	}
	var b strings.Builder
	writeLines(&b, head)
	emitKids(&b, kids, kept)
	writeLines(&b, tail)
	root[pnpmWorkspaceFile] = []byte(b.String())
	return nil
}

func pnpmPatchFiles(fsys iofs.FS, keys []string) ([]string, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	files := map[string]string{}
	if data, err := iofs.ReadFile(fsys, "package.json"); err == nil {
		var m struct {
			PNPM struct {
				Patched map[string]string `json:"patchedDependencies"`
			} `json:"pnpm"`
		}
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, fmt.Errorf("package.json: %w", err)
		}
		maps.Copy(files, m.PNPM.Patched)
	}
	data, err := iofs.ReadFile(fsys, pnpmWorkspaceFile)
	if err != nil && !errors.Is(err, iofs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", pnpmWorkspaceFile, err)
	}
	_, kids, _ := segment(splitLines(data), func(ln string) bool { return lineIndent(ln) == 0 && !strings.HasPrefix(ln, "#") })
	for _, k := range kids {
		if k.key != "patchedDependencies" {
			continue
		}
		doc, err := parseYAML([]byte(strings.Join(k.body, "")))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pnpmWorkspaceFile, err)
		}
		section, _ := doc.get("patchedDependencies")
		for _, pair := range section.pairs {
			files[unquoteScalar(pair.k)] = pair.v.s
		}
	}
	var out []string
	for _, key := range keys {
		file, ok := files[key]
		if !ok || file == "" {
			return nil, fmt.Errorf("the lockfile patches %s and no patchedDependencies in package.json or %s names its patch file (fix: run pnpm patch-commit again, or pnpm install)", key, pnpmWorkspaceFile)
		}
		out = append(out, file)
	}
	return out, nil
}

func selectFor(fsys iofs.FS, g *parsed, w port.Workspace, keep []string) (selection, error) {
	all := map[string]bool{}
	byName := map[string]port.Package{}
	for _, p := range w.Packages {
		all[p.Name] = true
		byName[p.Name] = p
	}
	s := selection{dirs: map[string]bool{".": true}, drop: map[string]map[string]bool{}, keys: map[string]bool{}, descs: map[string]bool{}}
	kept := map[string]bool{}
	starts := []port.Package{{Dir: "."}}
	for _, name := range keep {
		p, ok := byName[name]
		if !ok {
			return selection{}, fmt.Errorf("no workspace package is named %q (fix: name a package that shinsoku ls --packages lists)", name)
		}
		kept[name] = true
		s.dirs[p.Dir] = true
		starts = append(starts, p)
	}
	for _, p := range starts[1:] {
		peers, err := workspacePeers(fsys, p.Dir, all)
		if err != nil {
			return selection{}, err
		}
		for _, d := range append(slices.Clone(p.Deps), peers...) {
			if kept[d] {
				continue
			}
			if s.drop[p.Dir] == nil {
				s.drop[p.Dir] = map[string]bool{}
			}
			s.drop[p.Dir][d] = true
		}
	}
	for _, p := range starts {
		deps, err := packageDeps(fsys, p, all)
		if err != nil {
			return selection{}, err
		}
		if g.bind != nil {
			if deps, err = g.bind(p, deps); err != nil {
				return selection{}, err
			}
		}
		if err := s.walk(g, p, p.Dir, deps, map[string]bool{}); err != nil {
			return selection{}, err
		}
		refs, err := workspaceRefs(fsys, p, kept)
		if err != nil {
			return selection{}, err
		}
		for _, d := range refs {
			s.descs[descOf(g, d)] = true
		}
	}
	return s, nil
}

func (s *selection) walk(g *parsed, p port.Package, from string, deps []lockDep, seen map[string]bool) error {
	for _, d := range deps {
		s.descs[descOf(g, d)] = true
		key, kind, err := g.resolve(p, from, d)
		if err != nil {
			return err
		}
		if kind != hitEntry || seen[key] {
			continue
		}
		e, ok := g.entries[key]
		if !ok {
			return fmt.Errorf("the lockfile names %s without an entry (fix: regenerate the lockfile)", key)
		}
		seen[key] = true
		s.keys[key] = true
		if err := s.walk(g, p, key, e.deps, seen); err != nil {
			return err
		}
	}
	return nil
}

func descOf(g *parsed, d lockDep) string {
	if g.manager == kindBerry {
		return berryDesc(d.name, d.spec)
	}
	return d.name + "@" + d.spec
}

func workspacePeers(fsys iofs.FS, dir string, ws map[string]bool) ([]string, error) {
	var mf struct {
		Peers map[string]string `json:"peerDependencies"`
	}
	data, err := iofs.ReadFile(fsys, path.Join(dir, "package.json"))
	if err != nil {
		return nil, fmt.Errorf("%s/package.json: %w", dir, err)
	}
	if err := json.Unmarshal(data, &mf); err != nil {
		return nil, fmt.Errorf("%s/package.json: %w", dir, err)
	}
	var out []string
	for _, name := range slices.Sorted(maps.Keys(mf.Peers)) {
		if ws[name] {
			out = append(out, name)
		}
	}
	return out, nil
}

func workspaceRefs(fsys iofs.FS, p port.Package, kept map[string]bool) ([]lockDep, error) {
	groups, err := manifestGroups(fsys, p.Dir)
	if err != nil {
		return nil, err
	}
	var out []lockDep
	for _, g := range groups {
		for name, spec := range g {
			if kept[name] && name != p.Name {
				out = append(out, lockDep{name: name, spec: spec})
			}
		}
	}
	return out, nil
}

func manifestGroups(fsys iofs.FS, dir string) ([]map[string]string, error) {
	data, err := iofs.ReadFile(fsys, path.Join(dir, "package.json"))
	if err != nil {
		return nil, fmt.Errorf("%s/package.json: %w", dir, err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("%s/package.json: %w", dir, err)
	}
	var out []map[string]string
	for _, name := range depGroups {
		var g map[string]any
		if len(raw[name]) == 0 || json.Unmarshal(raw[name], &g) != nil {
			continue
		}
		m := map[string]string{}
		for k, v := range g {
			if s, ok := v.(string); ok {
				m[k] = s
			}
		}
		out = append(out, m)
	}
	return out, nil
}

func dropManifestRefs(fsys iofs.FS, s selection) (map[string][]byte, error) {
	out := map[string][]byte{}
	for _, dir := range slices.Sorted(maps.Keys(s.drop)) {
		rel := path.Join(dir, "package.json")
		data, err := iofs.ReadFile(fsys, rel)
		if err != nil {
			return nil, err
		}
		edited, changed, err := dropJSONDeps(data, s.drop[dir])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", rel, err)
		}
		if changed {
			out[dir] = append(edited, '\n')
		}
	}
	return out, nil
}

func lineIndent(line string) int {
	return len(line) - len(strings.TrimLeft(line, " "))
}

func lineKey(line string) string {
	k, _, err := splitYAMLKey(strings.TrimSpace(line))
	if err != nil {
		return ""
	}
	return k
}

func dropNested(lines []string, indent int, names map[string]bool) ([]string, bool) {
	var out []string
	changed := false
	for i := 0; i < len(lines); {
		ln := lines[i]
		if lineIndent(ln) != indent || !slices.Contains(depGroups, lineKey(ln)) {
			out = append(out, ln)
			i++
			continue
		}
		j := i + 1
		var kids []string
		for j < len(lines) && strings.TrimSpace(lines[j]) != "" && lineIndent(lines[j]) > indent {
			k := j + 1
			for k < len(lines) && strings.TrimSpace(lines[k]) != "" && lineIndent(lines[k]) > indent+2 {
				k++
			}
			if names[lineKey(lines[j])] {
				changed = true
			} else {
				kids = append(kids, lines[j:k]...)
			}
			j = k
		}
		closing := j < len(lines) && lineIndent(lines[j]) == indent && strings.HasPrefix(strings.TrimSpace(lines[j]), "}")
		if len(kids) > 0 {
			out = append(out, ln)
			out = append(out, kids...)
			if closing {
				out = append(out, lines[j])
			}
		}
		if closing {
			j++
		}
		i = j
	}
	return out, changed
}
