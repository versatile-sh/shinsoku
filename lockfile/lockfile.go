// Package lockfile hashes the external dependency closure a JS workspace package resolves in its lockfile.
package lockfile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/workspace/semver"
)

const (
	npmLock           = "package-lock.json"
	pnpmLock          = "pnpm-lock.yaml"
	yarnLock          = "yarn.lock"
	bunLock           = "bun.lock"
	bunLockB          = "bun.lockb"
	pnpmWorkspaceFile = "pnpm-workspace.yaml"
	kindNPM           = "npm"
	kindPNPM          = "pnpm"
	kindYarn          = "yarn"
	kindBerry         = "berry"
	kindBun           = "bun"
)

type lockDep struct {
	name     string
	spec     string
	optional bool
}

type lockEntry struct {
	key       string
	name      string
	version   string
	integrity string
	patch     string
	deps      []lockDep
}

type hitKind int

const (
	hitEntry hitKind = iota
	hitWorkspace
	hitMissing
)

type parsed struct {
	manager string
	version string
	direct  map[string][]lockDep
	entries map[string]lockEntry
	resolve func(pkg port.Package, from string, dep lockDep) (string, hitKind, error)
	bind    func(pkg port.Package, deps []lockDep) ([]lockDep, error)
}

// Files are the lockfile names Closures reads at the workspace root.
var Files = []string{npmLock, pnpmLock, yarnLock, bunLock, bunLockB}

// Closures returns, per workspace package, the digest of the lockfile entries its external dependencies reach.
// A missing lockfile returns an empty map; a lockfile that cannot be parsed returns an error.
func Closures(root, manager string, w port.Workspace) (map[string]string, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return ClosuresIn(r.FS(), manager, w)
}

// ClosuresIn is Closures over fsys, rooted at the workspace root.
func ClosuresIn(fsys iofs.FS, manager string, w port.Workspace) (map[string]string, error) {
	data, format, err := readLock(fsys, manager)
	if err != nil || data == nil {
		return map[string]string{}, err
	}
	g, err := parseAs(format, data)
	if err != nil {
		return nil, err
	}
	if err := fillDirect(fsys, g, w); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(w.Packages))
	for _, p := range w.Packages {
		sum, err := closeOne(g, p)
		if err != nil {
			return nil, err
		}
		out[p.Name] = sum
	}
	return out, nil
}

func parseAs(format string, data []byte) (*parsed, error) {
	switch format {
	case kindNPM:
		return parseNPM(data)
	case kindPNPM:
		return parsePNPM(data)
	case kindYarn:
		return parseYarn(data)
	case kindBerry:
		return parseBerry(data)
	case kindBun:
		return parseBun(data)
	}
	return nil, fmt.Errorf("unknown package manager %q (fix: use npm, pnpm, yarn or bun)", format)
}

func lockName(format string) string {
	switch format {
	case kindNPM:
		return npmLock
	case kindPNPM:
		return pnpmLock
	case kindBun:
		return bunLock
	}
	return yarnLock
}

func readLock(fsys iofs.FS, manager string) ([]byte, string, error) {
	var name, format string
	switch manager {
	case kindNPM:
		name, format = npmLock, kindNPM
	case kindPNPM:
		name, format = pnpmLock, kindPNPM
	case kindYarn:
		name, format = yarnLock, kindYarn
	case kindBerry:
		name, format = yarnLock, kindBerry
	case kindBun:
		name, format = bunLock, kindBun
	default:
		if !anyLock(fsys) {
			return nil, "", nil
		}
		return nil, "", fmt.Errorf("unknown package manager %q (fix: use npm, pnpm, yarn or bun)", manager)
	}
	data, err := iofs.ReadFile(fsys, name)
	if errors.Is(err, iofs.ErrNotExist) {
		if manager == kindBun {
			if _, statErr := iofs.Stat(fsys, bunLockB); statErr == nil {
				return nil, "", errors.New("bun.lockb is a binary lockfile (fix: run bun install --save-text-lockfile)")
			}
		}
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	return data, format, nil
}

func anyLock(fsys iofs.FS) bool {
	for _, name := range Files {
		if _, err := iofs.Stat(fsys, name); err == nil {
			return true
		}
	}
	return false
}

func fillDirect(fsys iofs.FS, g *parsed, w port.Workspace) error {
	names := map[string]bool{}
	for _, p := range w.Packages {
		names[p.Name] = true
	}
	g.direct = map[string][]lockDep{}
	for _, p := range w.Packages {
		deps, err := packageDeps(fsys, p, names)
		if err != nil {
			return err
		}
		if bind := g.bind; bind != nil {
			deps, err = bind(p, deps)
			if err != nil {
				return err
			}
		}
		g.direct[p.Name] = deps
	}
	return nil
}

func packageDeps(fsys iofs.FS, p port.Package, ws map[string]bool) ([]lockDep, error) {
	data, err := iofs.ReadFile(fsys, path.Join(p.Dir, "package.json"))
	if err != nil {
		return nil, fmt.Errorf("%s/package.json: %w", p.Dir, err)
	}
	var mf struct {
		Deps     map[string]string `json:"dependencies"`
		DevDeps  map[string]string `json:"devDependencies"`
		Optional map[string]string `json:"optionalDependencies"`
		Peers    map[string]string `json:"peerDependencies"`
		PeerMeta map[string]struct {
			Optional bool `json:"optional"`
		} `json:"peerDependenciesMeta"`
	}
	if err := json.Unmarshal(data, &mf); err != nil {
		return nil, fmt.Errorf("%s/package.json: %w", p.Dir, err)
	}
	seen := map[string]bool{}
	var out []lockDep
	add := func(group map[string]string, optional bool) {
		for _, name := range sortedKeys(group) {
			if ws[name] || seen[name] || strings.HasPrefix(group[name], "workspace:") {
				continue
			}
			seen[name] = true
			out = append(out, lockDep{name: name, spec: group[name], optional: optional})
		}
	}
	add(mf.Deps, false)
	add(mf.DevDeps, false)
	add(mf.Optional, true)
	for _, name := range sortedKeys(mf.Peers) {
		if ws[name] || seen[name] || mf.PeerMeta[name].Optional || strings.HasPrefix(mf.Peers[name], "workspace:") {
			continue
		}
		seen[name] = true
		out = append(out, lockDep{name: name, spec: mf.Peers[name]})
	}
	return out, nil
}

func sortedKeys(m map[string]string) []string {
	return slices.Sorted(maps.Keys(m))
}

func closeOne(g *parsed, p port.Package) (string, error) {
	seen := map[string]bool{}
	var got []lockEntry
	var walk func(from string, deps []lockDep) error
	walk = func(from string, deps []lockDep) error {
		for _, d := range deps {
			key, kind, err := g.resolve(p, from, d)
			if err != nil {
				return err
			}
			if kind != hitEntry {
				continue
			}
			if seen[key] {
				continue
			}
			e, ok := g.entries[key]
			if !ok {
				return fmt.Errorf("the lockfile names %s without an entry (fix: regenerate the lockfile)", key)
			}
			seen[key] = true
			got = append(got, e)
			if err := walk(key, e.deps); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(p.Dir, g.direct[p.Name]); err != nil {
		return "", err
	}
	return digest(g.manager, g.version, got), nil
}

func digest(manager, version string, entries []lockEntry) string {
	slices.SortFunc(entries, func(a, b lockEntry) int {
		if c := strings.Compare(a.key, b.key); c != 0 {
			return c
		}
		if c := strings.Compare(a.version, b.version); c != 0 {
			return c
		}
		return strings.Compare(a.integrity+"\x00"+a.patch, b.integrity+"\x00"+b.patch)
	})
	var b strings.Builder
	b.WriteString(manager)
	b.WriteByte('\n')
	b.WriteString(version)
	b.WriteByte('\n')
	for _, e := range entries {
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\n", e.key, e.name, e.version, e.integrity, e.patch)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func satisfies(version, spec string) bool {
	spec = strings.TrimSpace(spec)
	switch {
	case spec == "" || spec == "*" || spec == "latest":
		return true
	case strings.HasPrefix(spec, "workspace:") || strings.HasPrefix(spec, "catalog:") || strings.HasPrefix(spec, "link:") || strings.HasPrefix(spec, "file:") || strings.HasPrefix(spec, "git"):
		return false
	}
	r, err := semver.ParseRange(spec)
	if err != nil {
		return version == strings.TrimPrefix(spec, "=")
	}
	v, err := semver.Parse(version)
	if err != nil {
		return false
	}
	return r.Match(v)
}

func patchOf(version string) string {
	const mark = "patch_hash="
	i := strings.Index(version, mark)
	if i < 0 {
		return ""
	}
	rest := version[i+len(mark):]
	if j := strings.IndexByte(rest, ')'); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

func splitNameVersion(key string) (string, string) {
	key = strings.TrimPrefix(key, "/")
	if strings.HasPrefix(key, "@") {
		rest := key[1:]
		i := strings.IndexByte(rest, '@')
		if i < 0 {
			return key, ""
		}
		return "@" + rest[:i], rest[i+1:]
	}
	name, version, _ := strings.Cut(key, "@")
	return name, version
}

func semverOf(version string) string {
	if i := strings.IndexByte(version, '('); i >= 0 {
		return version[:i]
	}
	return version
}
