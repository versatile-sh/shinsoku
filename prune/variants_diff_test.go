//go:build prunediff && linux

package prune_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/prune"
)

type variant struct {
	fixture    string
	edit       func(t *testing.T, dir string)
	regen      [][]string
	patch      []string
	production []bool
	probe      string
	want       string
}

const versionOfMS = "process.stdout.write(require(require.resolve('ms/package.json', {paths: ['packages/b']})).version)"

const pinnedVersions = "const v = (n, from) => require(require.resolve(n + '/package.json', {paths: [from]})); const at = (n, from) => require('path').dirname(require.resolve(n + '/package.json', {paths: [from]})); process.stdout.write([v('ms', at('debug', 'apps/web')).version, v('ms', 'packages/b').version, v('wrappy', at('once', 'packages/a')).version].join(' '))"

const patchedMS = "process.stdout.write(String(require(require.resolve('ms', {paths: ['packages/b']})).patched))"

var npmInstall = []string{"npm", "install", "--ignore-scripts", "--no-audit", "--no-fund"}

var variants = map[string]variant{
	"npm overrides": {
		fixture: "npm",
		edit: func(t *testing.T, dir string) {
			setJSON(t, dir, "package.json", "overrides", map[string]any{"debug": map[string]any{"ms": "2.1.1"}, "wrappy": "1.0.1"})
			if err := os.Remove(filepath.Join(dir, "package-lock.json")); err != nil {
				t.Fatal(err)
			}
		},
		regen: [][]string{npmInstall},
		probe: pinnedVersions, want: "2.1.1 2.1.3 1.0.1",
	},
	"yarn 1 resolutions": {
		fixture: "yarn",
		edit: func(t *testing.T, dir string) {
			setJSON(t, dir, "package.json", "resolutions", map[string]any{"ms": "2.1.2"})
		},
		regen: [][]string{{"npx", "-y", "yarn@1.22.22", "install", "--ignore-scripts", "--non-interactive"}},
		probe: versionOfMS, want: "2.1.2",
	},
	"pnpm overrides and catalog": {
		fixture: "pnpm",
		edit: func(t *testing.T, dir string) {
			appendFile(t, filepath.Join(dir, "pnpm-workspace.yaml"), "catalog:\n  ms: 2.1.3\n")
			setJSON(t, dir, "packages/b/package.json", "dependencies", map[string]any{"d": "workspace:*", "ms": "catalog:"})
			setJSON(t, dir, "package.json", "pnpm", map[string]any{"overrides": map[string]any{"wrappy": "1.0.1"}})
		},
		regen: [][]string{{"pnpm", "install", "--no-frozen-lockfile", "--ignore-scripts"}},
		probe: pinnedVersions, want: "2.1.2 2.1.3 1.0.1",
	},
	"npm workspace peer": {
		fixture: "npm",
		edit: func(t *testing.T, dir string) {
			setJSON(t, dir, "packages/b/package.json", "peerDependencies", map[string]any{"other": "*"})
		},
		regen:      [][]string{npmInstall},
		production: []bool{false, true},
	},
	"pnpm workspace peer": {
		fixture: "pnpm",
		edit: func(t *testing.T, dir string) {
			setJSON(t, dir, "packages/b/package.json", "peerDependencies", map[string]any{"other": "workspace:*"})
		},
		regen:      [][]string{{"pnpm", "install", "--no-frozen-lockfile", "--ignore-scripts"}},
		production: []bool{false, true},
	},
	"bun patches": {
		fixture: "bun",
		regen:   [][]string{{"bun", "install", "--frozen-lockfile", "--ignore-scripts"}},
		patch:   []string{"ms@2.1.3", "is-number@7.0.0"},
		probe:   patchedMS, want: "yes",
	},
}

func TestPrunedVariantWorkspaceInstallsFrozen(t *testing.T) {
	for _, name := range slices.Sorted(maps.Keys(variants)) {
		v := variants[name]
		for _, production := range cmpOr(v.production, []bool{false}) {
			label := name
			if production {
				label += "/production"
			}
			t.Run(label, func(t *testing.T) {
				src := copyFixture(t, v.fixture)
				if v.edit != nil {
					v.edit(t, src)
				}
				for _, argv := range v.regen {
					spawn(t, src, argv)
				}
				for _, pkg := range v.patch {
					bunPatch(t, src, pkg)
				}
				out := filepath.Join(t.TempDir(), "out")
				if _, err := prune.PruneJS(prune.JSOptions{Root: src, Out: out, Targets: []string{"web"}, Docker: true, Production: production}); err != nil {
					t.Fatal(err)
				}
				dir := filepath.Join(out, prune.JSONDir)
				spawn(t, dir, installs[v.fixture])
				layer(t, filepath.Join(out, prune.FullDir), dir)
				if got := spawn(t, dir, []string{"node", "apps/web/index.js"}); strings.TrimSpace(got) != "abdcd" {
					t.Errorf("apps/web printed %q", got)
				}
				if v.probe != "" {
					if got := spawn(t, dir, []string{"node", "-e", v.probe}); got != v.want {
						t.Errorf("packages/b resolves %q, want %q", got, v.want)
					}
				}
			})
		}
	}
}

func cmpOr(a, b []bool) []bool {
	if len(a) > 0 {
		return a
	}
	return b
}

var editDir = regexp.MustCompile(`node_modules/[^\s"']+`)

func bunPatch(t *testing.T, dir, pkg string) {
	t.Helper()
	got := spawn(t, dir, []string{"bun", "patch", pkg})
	rel := editDir.FindString(got)
	if rel == "" {
		t.Fatalf("bun patch %s printed no folder:\n%s", pkg, got)
	}
	markPatched(t, filepath.Join(dir, rel, "index.js"))
	spawn(t, dir, []string{"bun", "patch", "--commit", rel})
}

func setJSON(t *testing.T, dir, rel, key string, value any) {
	t.Helper()
	file := filepath.Join(dir, rel)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	doc[key] = value
	if data, err = json.Marshal(doc); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func appendFile(t *testing.T, file, text string) {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, append(data, text...), 0o644); err != nil {
		t.Fatal(err)
	}
}
