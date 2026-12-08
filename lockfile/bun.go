package lockfile

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
)

type bunMeta struct {
	Deps         map[string]string `json:"dependencies"`
	DevDeps      map[string]string `json:"devDependencies"`
	Optional     map[string]string `json:"optionalDependencies"`
	Peers        map[string]string `json:"peerDependencies"`
	OptionalPeer []string          `json:"optionalPeers"`
}

type bunPkg struct {
	id        string
	version   string
	integrity string
	workspace bool
	meta      bunMeta
}

func parseBun(data []byte) (*parsed, error) {
	var file struct {
		Version    int `json:"lockfileVersion"`
		Workspaces map[string]struct {
			Name string `json:"name"`
		} `json:"workspaces"`
		Packages  map[string]json.RawMessage `json:"packages"`
		Overrides map[string]string          `json:"overrides"`
	}
	if err := json.Unmarshal([]byte(stripJSONC(string(data))), &file); err != nil {
		return nil, fmt.Errorf("bun.lock: %w (fix: regenerate it with bun install)", err)
	}
	if file.Version < 0 || file.Version > 2 {
		return nil, fmt.Errorf("unsupported bun lockfile version %d (fix: regenerate it with bun install --save-text-lockfile)", file.Version)
	}
	pkgs := map[string]bunPkg{}
	for key, raw := range file.Packages {
		pkg, err := decodeBun(raw)
		if err != nil {
			return nil, fmt.Errorf("bun.lock package %s: %w (fix: regenerate it with bun install)", key, err)
		}
		pkgs[key] = pkg
	}
	g := &parsed{manager: kindBun, version: fmt.Sprintf("%d", file.Version), entries: map[string]lockEntry{}}
	for key, pkg := range pkgs {
		if pkg.workspace {
			continue
		}
		g.entries[key] = lockEntry{
			key: key, name: pkgName(pkg.id), version: pkg.version, integrity: pkg.integrity,
			deps: bunDeps(key, pkg.meta, pkgs),
		}
	}
	g.resolve = func(p port.Package, _ string, dep lockDep) (string, hitKind, error) {
		spec := dep.spec
		if over, ok := file.Overrides[dep.name]; ok && !strings.Contains(over, ":") {
			spec = over
		}
		if strings.HasPrefix(spec, "workspace:") {
			return "", hitWorkspace, nil
		}
		ws, wsDir := p.Name, p.Dir
		if wsDir == "." {
			wsDir = ""
		}
		if dir, ok := file.Workspaces[wsDir]; ok && dir.Name != "" {
			ws = dir.Name
		}
		if key, ok := bunMatch(pkgs, ws, dep.name, spec); ok {
			if pkgs[key].workspace {
				return "", hitWorkspace, nil
			}
			return key, hitEntry, nil
		}
		return "", hitMissing, nil
	}
	return g, nil
}

func decodeBun(raw json.RawMessage) (bunPkg, error) {
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return bunPkg{}, err
	}
	if len(parts) == 0 {
		return bunPkg{}, fmt.Errorf("empty package tuple")
	}
	var id string
	if err := json.Unmarshal(parts[0], &id); err != nil {
		return bunPkg{}, err
	}
	pkg := bunPkg{id: id, workspace: strings.Contains(id, "@workspace:")}
	_, pkg.version = splitNameVersion(id)
	if len(parts) >= 3 {
		var meta bunMeta
		if err := json.Unmarshal(parts[2], &meta); err != nil && string(parts[2]) != "null" {
			return bunPkg{}, err
		}
		pkg.meta = meta
	}
	if len(parts) >= 4 {
		_ = json.Unmarshal(parts[3], &pkg.integrity)
	}
	return pkg, nil
}

func bunDeps(key string, meta bunMeta, pkgs map[string]bunPkg) []lockDep {
	optPeer := map[string]bool{}
	for _, name := range meta.OptionalPeer {
		optPeer[name] = true
	}
	groups := []struct {
		m        map[string]string
		optional bool
		peer     bool
	}{
		{meta.Deps, false, false},
		{meta.DevDeps, false, false},
		{meta.Optional, true, false},
		{meta.Peers, false, true},
	}
	seen := map[string]bool{}
	var out []lockDep
	for _, group := range groups {
		for _, name := range sortedKeys(group.m) {
			if seen[name] {
				continue
			}
			spec := group.m[name]
			optional := group.optional
			if group.peer && optPeer[name] {
				if _, nested := nestedBun(key, name, pkgs); !nested {
					if _, hoisted := pkgs[name]; !hoisted {
						continue
					}
				}
				optional = true
			}
			if nested, ok := nestedBun(key, name, pkgs); ok {
				spec = "=" + nested.version
			}
			seen[name] = true
			out = append(out, lockDep{name: name, spec: spec, optional: optional})
		}
	}
	return out
}

func nestedBun(key, name string, pkgs map[string]bunPkg) (bunPkg, bool) {
	if pkg, ok := pkgs[key+"/"+name]; ok {
		return pkg, true
	}
	cur := key
	for {
		parent := parentPkgKey(cur)
		if parent == "" {
			return bunPkg{}, false
		}
		if pkg, ok := pkgs[parent+"/"+name]; ok {
			return pkg, true
		}
		cur = parent
	}
}

func parentPkgKey(key string) string {
	parts := splitPkgPath(key)
	if len(parts) < 2 {
		return ""
	}
	return strings.Join(parts[:len(parts)-1], "/")
}

func splitPkgPath(key string) []string {
	segs := strings.Split(key, "/")
	var out []string
	for i := 0; i < len(segs); i++ {
		if strings.HasPrefix(segs[i], "@") && i+1 < len(segs) {
			out = append(out, segs[i]+"/"+segs[i+1])
			i++
			continue
		}
		out = append(out, segs[i])
	}
	return out
}

func bunMatch(pkgs map[string]bunPkg, workspace, name, spec string) (string, bool) {
	scoped := workspace + "/" + name
	if pkg, ok := pkgs[scoped]; ok && !pkg.workspace && satisfies(pkg.version, spec) {
		return scoped, true
	}
	if pkg, ok := pkgs[name]; ok && !pkg.workspace && satisfies(pkg.version, spec) {
		return name, true
	}
	var keys []string
	for key, pkg := range pkgs {
		if pkg.workspace || key == name || key == scoped {
			continue
		}
		if pkgName(pkg.id) == name && satisfies(pkg.version, spec) {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return "", false
	}
	slicesMin(keys)
	return keys[0], true
}

func slicesMin(keys []string) {
	for i := 1; i < len(keys); i++ {
		if keys[i] < keys[0] {
			keys[0], keys[i] = keys[i], keys[0]
		}
	}
}

func pkgName(id string) string {
	name, _ := splitNameVersion(id)
	return name
}
