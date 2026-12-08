package lockfile

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
)

type npmPkg struct {
	Version   string            `json:"version"`
	Resolved  string            `json:"resolved"`
	Integrity string            `json:"integrity"`
	Name      string            `json:"name"`
	Link      bool              `json:"link"`
	Deps      map[string]string `json:"dependencies"`
	DevDeps   map[string]string `json:"devDependencies"`
	Optional  map[string]string `json:"optionalDependencies"`
	Peers     map[string]string `json:"peerDependencies"`
	PeerMeta  map[string]struct {
		Optional bool `json:"optional"`
	} `json:"peerDependenciesMeta"`
}

func parseNPM(data []byte) (*parsed, error) {
	var file struct {
		Version  int               `json:"lockfileVersion"`
		Packages map[string]npmPkg `json:"packages"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("package-lock.json: %w (fix: regenerate it with npm)", err)
	}
	if file.Version != 2 && file.Version != 3 {
		return nil, fmt.Errorf("unsupported npm lockfile version %d (fix: regenerate it with npm lockfileVersion 2 or 3)", file.Version)
	}
	if file.Packages == nil {
		return nil, fmt.Errorf("package-lock.json has no packages map (fix: regenerate it with npm)")
	}
	g := &parsed{manager: kindNPM, version: fmt.Sprintf("%d", file.Version), entries: map[string]lockEntry{}}
	for key, pkg := range file.Packages {
		if key == "" || pkg.Link || !strings.Contains(key, "node_modules/") {
			continue
		}
		g.entries[key] = lockEntry{
			key: key, name: npmName(key, pkg.Name), version: pkg.Version, integrity: pkg.Integrity,
			deps: npmDeps(pkg),
		}
	}
	g.resolve = func(p port.Package, from string, dep lockDep) (string, hitKind, error) {
		if from == "" {
			from = p.Dir
		}
		key, found := npmFind(file.Packages, from, dep.name)
		if !found {
			return "", hitMissing, nil
		}
		if _, ok := g.entries[key]; !ok {
			return "", hitWorkspace, nil
		}
		return key, hitEntry, nil
	}
	return g, nil
}

func npmDeps(pkg npmPkg) []lockDep {
	opt := map[string]bool{}
	for name, meta := range pkg.PeerMeta {
		if meta.Optional {
			opt[name] = true
		}
	}
	groups := []map[string]string{pkg.Deps, pkg.DevDeps, pkg.Optional, pkg.Peers}
	seen := map[string]bool{}
	var out []lockDep
	for i, group := range groups {
		for _, name := range sortedKeys(group) {
			if seen[name] || (i == 3 && opt[name]) {
				continue
			}
			seen[name] = true
			out = append(out, lockDep{name: name, spec: group[name], optional: i == 2 || opt[name]})
		}
	}
	return out
}

func npmName(key, explicit string) string {
	if explicit != "" {
		return explicit
	}
	i := strings.LastIndex(key, "node_modules/")
	if i < 0 {
		return key
	}
	return key[i+len("node_modules/"):]
}

func npmFind(packages map[string]npmPkg, from, name string) (string, bool) {
	if key, ok := npmHit(packages, from+"/node_modules/"+name); ok {
		return key, true
	}
	cur := from
	for {
		parent, ok := npmParent(cur)
		base := "node_modules/" + name
		if ok {
			base = parent + "node_modules/" + name
		}
		if key, found := npmHit(packages, base); found {
			return key, true
		}
		if !ok {
			return "", false
		}
		cur = strings.TrimSuffix(parent, "/")
	}
}

func npmHit(packages map[string]npmPkg, key string) (string, bool) {
	pkg, ok := packages[key]
	if !ok || pkg.Version == "" {
		return "", false
	}
	return key, true
}

func npmParent(key string) (string, bool) {
	parent, _, ok := reverseCut(key, "node_modules/")
	if !ok || parent == "" {
		return "", false
	}
	return parent, true
}

func reverseCut(s, sep string) (string, string, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return "", "", false
	}
	return s[:i], s[i+len(sep):], true
}
