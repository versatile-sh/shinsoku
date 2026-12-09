package lockfile

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
)

func parseYarn(data []byte) (*parsed, error) {
	text := string(data)
	if !strings.Contains(text, "# yarn lockfile v1") {
		return nil, fmt.Errorf("yarn.lock is not a yarn 1 lockfile (fix: regenerate it with yarn 1, or set the package manager to yarn 2 or later)")
	}
	entries, order, err := yarnEntries(text)
	if err != nil {
		return nil, err
	}
	g := &parsed{manager: kindYarn, version: "1", entries: map[string]lockEntry{}}
	byDesc := map[string]string{}
	for _, desc := range order {
		e := entries[desc]
		key := e.descs[0]
		if _, ok := g.entries[key]; !ok {
			g.entries[key] = lockEntry{key: key, name: yarnName(key), version: e.version, integrity: e.integrity, deps: e.deps}
		}
		for _, d := range e.descs {
			byDesc[d] = key
		}
	}
	g.resolve = func(_ port.Package, _ string, dep lockDep) (string, hitKind, error) {
		key, ok := byDesc[dep.name+"@"+dep.spec]
		if !ok {
			return "", hitMissing, nil
		}
		e := g.entries[key]
		if e.integrity == "" && e.version != "" && strings.Contains(key, "@workspace:") {
			return "", hitWorkspace, nil
		}
		return key, hitEntry, nil
	}
	return g, nil
}

type yarnRaw struct {
	descs     []string
	version   string
	integrity string
	deps      []lockDep
}

func yarnEntries(text string) (map[string]yarnRaw, []string, error) {
	by := map[string]yarnRaw{}
	var order []string
	var cur *yarnRaw
	inDeps := false
	depIndent := 0
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(raw) == "" || strings.HasPrefix(strings.TrimSpace(raw), "#") {
			continue
		}
		indent := len(raw) - len(strings.TrimLeft(raw, " "))
		text := strings.TrimSpace(raw)
		if indent == 0 {
			if !strings.HasSuffix(text, ":") {
				return nil, nil, fmt.Errorf("yarn.lock has a broken entry %q (fix: regenerate it with yarn 1)", text)
			}
			descs := splitDescs(strings.TrimSuffix(text, ":"))
			if len(descs) == 0 {
				return nil, nil, fmt.Errorf("yarn.lock has an empty entry (fix: regenerate it with yarn 1)")
			}
			entry := yarnRaw{descs: descs}
			cur = &entry
			inDeps = false
			for _, d := range descs {
				by[d] = entry
				order = append(order, d)
			}
			continue
		}
		if cur == nil {
			return nil, nil, fmt.Errorf("yarn.lock starts inside an entry (fix: regenerate it with yarn 1)")
		}
		if inDeps && indent > depIndent {
			name, spec := splitYarnField(text)
			cur.deps = append(cur.deps, lockDep{name: name, spec: unquoteScalar(spec)})
			for _, d := range cur.descs {
				by[d] = *cur
			}
			continue
		}
		inDeps = false
		key, val := splitYarnField(text)
		switch key {
		case "version":
			cur.version = unquoteScalar(val)
		case "integrity":
			cur.integrity = unquoteScalar(val)
		case "dependencies":
			inDeps = true
			depIndent = indent
		}
		for _, d := range cur.descs {
			by[d] = *cur
		}
	}
	return by, order, nil
}

func splitDescs(s string) []string {
	var out []string
	var b strings.Builder
	q := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if q != 0 {
			if c == q {
				q = 0
				continue
			}
			b.WriteByte(c)
			continue
		}
		if c == '"' || c == '\'' {
			q = c
			continue
		}
		if c == ',' {
			if item := strings.TrimSpace(b.String()); item != "" {
				out = append(out, item)
			}
			b.Reset()
			continue
		}
		b.WriteByte(c)
	}
	if item := strings.TrimSpace(b.String()); item != "" {
		out = append(out, item)
	}
	return out
}

func splitYarnField(text string) (string, string) {
	if i := strings.Index(text, ": "); i >= 0 {
		return text[:i], strings.TrimSpace(text[i+2:])
	}
	if strings.HasSuffix(text, ":") {
		return strings.TrimSuffix(text, ":"), ""
	}
	name, val, _ := strings.Cut(text, " ")
	return name, strings.TrimSpace(val)
}

func yarnName(desc string) string {
	if strings.HasPrefix(desc, "@") {
		if i := strings.LastIndex(desc, "@"); i > 0 {
			return desc[:i]
		}
	}
	name, _, _ := strings.Cut(desc, "@")
	return name
}

func parseBerry(data []byte) (*parsed, error) {
	doc, err := parseYAML(data)
	if err != nil {
		return nil, fmt.Errorf("yarn.lock: %w", err)
	}
	meta, ok := doc.get("__metadata")
	if !ok {
		return nil, fmt.Errorf("yarn.lock has no __metadata (fix: regenerate it with yarn 2 or later)")
	}
	ver, ok := meta.get("version")
	if !ok || ver.s == "" {
		return nil, fmt.Errorf("yarn.lock __metadata has no version (fix: regenerate it with yarn 2 or later)")
	}
	g := &parsed{manager: kindBerry, version: ver.s, entries: map[string]lockEntry{}}
	byDesc := map[string]string{}
	workspaces := map[string][]lockDep{}
	for _, pair := range doc.pairs {
		if pair.k == "__metadata" {
			continue
		}
		if strings.Contains(pair.k, "@workspace:") {
			resolution, _ := pair.v.get("resolution")
			if i := strings.Index(resolution.s, "@workspace:"); i >= 0 {
				workspaces[resolution.s[i+len("@workspace:"):]] = berryDeps(pair.v)
			}
			continue
		}
		g.entries[pair.k] = berryEntry(pair.k, pair.v)
		for _, d := range berryDescs(pair.k) {
			byDesc[d] = pair.k
		}
	}
	g.bind = func(p port.Package, deps []lockDep) ([]lockDep, error) {
		locked, ok := workspaces[p.Dir]
		if !ok {
			return deps, nil
		}
		specs := map[string]string{}
		for _, d := range locked {
			specs[d.name] = d.spec
		}
		out := make([]lockDep, len(deps))
		for i, d := range deps {
			if spec, ok := specs[d.name]; ok {
				d.spec = spec
			}
			out[i] = d
		}
		return out, nil
	}
	g.resolve = func(_ port.Package, _ string, dep lockDep) (string, hitKind, error) {
		desc := berryDesc(dep.name, dep.spec)
		if strings.Contains(desc, "@workspace:") {
			return "", hitWorkspace, nil
		}
		key, ok := byDesc[desc]
		if !ok {
			return "", hitMissing, nil
		}
		return key, hitEntry, nil
	}
	return g, nil
}

func berryEntry(key string, v yVal) lockEntry {
	version, _ := v.get("version")
	checksum, _ := v.get("checksum")
	resolution, _ := v.get("resolution")
	patch := ""
	if strings.Contains(resolution.s, "patch:") || strings.Contains(resolution.s, "#") {
		patch = resolution.s
	}
	deps := berryDeps(v)
	if inner, ok := patchedDesc(berryDescs(key)[0]); ok {
		deps = append(deps, inner)
	}
	return lockEntry{
		key: key, name: yarnName(berryDescs(key)[0]), version: version.s, integrity: checksum.s, patch: patch,
		deps: deps,
	}
}

func patchedDesc(desc string) (lockDep, bool) {
	_, rest, ok := strings.Cut(desc, "@patch:")
	if !ok {
		return lockDep{}, false
	}
	rest, _, _ = strings.Cut(rest, "#")
	inner, err := url.PathUnescape(rest)
	if err != nil || len(inner) < 2 {
		return lockDep{}, false
	}
	i := strings.IndexByte(inner[1:], '@') + 1
	if i == 0 {
		return lockDep{}, false
	}
	return lockDep{name: inner[:i], spec: inner[i+1:]}, true
}

func berryDeps(v yVal) []lockDep {
	opt := map[string]bool{}
	if meta, ok := v.get("peerDependenciesMeta"); ok {
		for _, pair := range meta.pairs {
			if flag, ok := pair.v.get("optional"); ok && flag.s == "true" {
				opt[pair.k] = true
			}
		}
	}
	if meta, ok := v.get("dependenciesMeta"); ok {
		for _, pair := range meta.pairs {
			if flag, ok := pair.v.get("optional"); ok && flag.s == "true" {
				opt[pair.k] = true
			}
		}
	}
	var out []lockDep
	seen := map[string]bool{}
	for _, group := range []string{"dependencies", "devDependencies", "optionalDependencies", "peerDependencies"} {
		block, ok := v.get(group)
		if !ok {
			continue
		}
		for _, dep := range block.pairs {
			if seen[dep.k] || opt[dep.k] {
				continue
			}
			seen[dep.k] = true
			out = append(out, lockDep{name: dep.k, spec: dep.v.s, optional: group == "optionalDependencies"})
		}
	}
	return out
}

func berryDescs(key string) []string {
	parts := strings.Split(unquoteScalar(key), ",")
	for i, p := range parts {
		parts[i] = strings.TrimSpace(p)
	}
	return parts
}

func berryDesc(name, spec string) string {
	if strings.Contains(spec, ":") {
		return name + "@" + spec
	}
	return name + "@npm:" + spec
}
