package lockfile

import (
	"fmt"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
)

func parsePNPM(data []byte) (*parsed, error) {
	doc, err := parseYAML(data)
	if err != nil {
		return nil, fmt.Errorf("pnpm-lock.yaml: %w", err)
	}
	ver, _ := doc.get("lockfileVersion")
	version := ver.s
	major, _, _ := strings.Cut(version, ".")
	if major != "6" && major != "9" {
		return nil, fmt.Errorf("unsupported pnpm lockfile version %q (fix: regenerate it with pnpm lockfile version 6 or 9)", version)
	}
	v6 := major == "6"
	imps, _ := doc.get("importers")
	importers := map[string]map[string]string{}
	for _, pair := range imps.pairs {
		importers[pair.k] = pnpmImporter(pair.v)
	}
	pkgs, _ := doc.get("packages")
	snaps, _ := doc.get("snapshots")
	g := &parsed{manager: kindPNPM, version: version, entries: map[string]lockEntry{}}
	for _, pair := range pkgs.pairs {
		if strings.HasPrefix(pair.k, "@") && !strings.Contains(pair.k, "/") && !strings.Contains(pair.k, "@") {
			continue
		}
		snap := pair.v
		if !v6 {
			if s, ok := snaps.get(pair.k); ok {
				snap = s
			}
		}
		g.entries[strings.TrimPrefix(pair.k, "/")] = pnpmEntry(pair.k, pair.v, snap)
	}
	if !v6 {
		for _, pair := range snaps.pairs {
			key := strings.TrimPrefix(pair.k, "/")
			if _, ok := g.entries[key]; ok {
				continue
			}
			base := key
			if i := strings.IndexByte(base, '('); i >= 0 {
				base = base[:i]
			}
			body, ok := pkgs.get(base)
			if !ok {
				body, ok = pkgs.get("/" + base)
			}
			if !ok {
				return nil, fmt.Errorf("pnpm-lock.yaml snapshot %s has no package (fix: run pnpm install)", pair.k)
			}
			g.entries[key] = pnpmEntry(pair.k, body, pair.v)
		}
	}
	g.bind = func(p port.Package, deps []lockDep) ([]lockDep, error) {
		got, ok := importers[p.Dir]
		if !ok && len(deps) > 0 {
			return nil, fmt.Errorf("pnpm-lock.yaml has no importer for %s (fix: run pnpm install)", p.Dir)
		}
		var out []lockDep
		for _, d := range deps {
			ver, ok := got[d.name]
			if !ok || strings.HasPrefix(ver, "link:") {
				if d.optional || strings.HasPrefix(ver, "link:") {
					continue
				}
				return nil, fmt.Errorf("pnpm-lock.yaml does not resolve %s for %s (fix: run pnpm install)", d.name, p.Name)
			}
			out = append(out, lockDep{name: d.name, spec: ver, optional: d.optional})
		}
		return out, nil
	}
	g.resolve = func(_ port.Package, _ string, dep lockDep) (string, hitKind, error) {
		if strings.HasPrefix(dep.spec, "link:") {
			return "", hitWorkspace, nil
		}
		key := dep.name + "@" + dep.spec
		if _, ok := g.entries[key]; ok {
			return key, hitEntry, nil
		}
		return "", hitMissing, nil
	}
	return g, nil
}

func pnpmImporter(v yVal) map[string]string {
	out := map[string]string{}
	for _, group := range []string{"dependencies", "devDependencies", "optionalDependencies", "peerDependencies"} {
		block, ok := v.get(group)
		if !ok {
			continue
		}
		for _, dep := range block.pairs {
			ver, ok := dep.v.get("version")
			if ok {
				out[dep.k] = ver.s
			}
		}
	}
	return out
}

func pnpmEntry(key string, body, depsFrom yVal) lockEntry {
	bare := strings.TrimPrefix(key, "/")
	name, version := splitNameVersion(bare)
	integrity := ""
	if res, ok := body.get("resolution"); ok {
		if sum, ok := res.get("integrity"); ok {
			integrity = sum.s
		}
	}
	return lockEntry{
		key: bare, name: name, version: semverOf(version), integrity: integrity, patch: patchOf(version),
		deps: pnpmDeps(depsFrom),
	}
}

func pnpmDeps(v yVal) []lockDep {
	opt := map[string]bool{}
	if meta, ok := v.get("peerDependenciesMeta"); ok {
		for _, pair := range meta.pairs {
			if flag, ok := pair.v.get("optional"); ok && flag.s == "true" {
				opt[pair.k] = true
			}
		}
	}
	var out []lockDep
	seen := map[string]bool{}
	for _, group := range []string{"dependencies", "optionalDependencies", "devDependencies", "peerDependencies"} {
		block, ok := v.get(group)
		if !ok {
			continue
		}
		optional := group == "optionalDependencies"
		for _, dep := range block.pairs {
			if seen[dep.k] || opt[dep.k] {
				continue
			}
			if group == "peerDependencies" && strings.ContainsAny(dep.v.s, "* ^~<>|") {
				continue
			}
			seen[dep.k] = true
			out = append(out, lockDep{name: dep.k, spec: dep.v.s, optional: optional})
		}
	}
	return out
}
