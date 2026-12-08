package workspace_test

import (
	"os"
	"path/filepath"
	"testing"
)

type fixture struct {
	name    string
	files   map[string]string
	manager string
	paths   map[string]string
	closure map[string][]string
}

func pkg(name, rest string) string {
	if rest == "" {
		return `{"name":"` + name + `","version":"1.0.0","scripts":{"build":"echo ` + name + `"}}`
	}
	return `{"name":"` + name + `","version":"1.0.0","scripts":{"build":"echo ` + name + `"},` + rest + `}`
}

var diamondPaths = map[string]string{"a": "packages/a", "b": "packages/b", "c": "packages/c", "d": "packages/d", "web": "apps/web"}

var diamondClosure = map[string][]string{"a": {"b", "c", "d"}, "b": {"d"}, "c": {"d"}, "d": nil, "web": {"a", "b", "c", "d"}}

func diamond(root, a, b, c, web string) map[string]string {
	return map[string]string{
		"package.json":                         root,
		"packages/a/package.json":              pkg("a", a),
		"packages/b/package.json":              pkg("b", b),
		"packages/c/package.json":              pkg("c", c),
		"packages/d/package.json":              pkg("d", ""),
		"apps/web/package.json":                pkg("web", web),
		"packages/node_modules/x/package.json": `{"name":"x"}`,
		"packages/noname/package.json":         `{"version":"1.0.0"}`,
		"packages/empty/README.md":             "no package here",
	}
}

func fixtures() []fixture {
	npmRoot := `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["packages/*","apps/*"]}`
	withPM := func(pm string) string {
		return `{"name":"root","private":true,"packageManager":"` + pm + `","workspaces":["packages/*","apps/*"]}`
	}
	pnpmYAML := "packages:\n  - \"packages/*\"\n  - apps/*\n  - \"!packages/z\"\n"
	pnpm := diamond(`{"name":"root","private":true,"packageManager":"pnpm@9.15.0"}`,
		`"dependencies":{"b":"workspace:*","c":"workspace:^1.0.0","z":"workspace:*"}`,
		`"devDependencies":{"d":"workspace:~1.0.0"}`,
		`"optionalDependencies":{"d":"workspace:*"},"dependencies":{"b":"*"}`,
		`"dependencies":{"a":"workspace:*"}`)
	pnpm["pnpm-workspace.yaml"] = pnpmYAML
	pnpm["packages/z/package.json"] = pkg("z", "")
	pnpmLink := diamond(`{"name":"root","private":true,"packageManager":"pnpm@9.15.0"}`,
		`"dependencies":{"b":"*","c":"^1.0.0"}`, `"devDependencies":{"d":"1.0.0"}`, `"optionalDependencies":{"d":"~1.0.0"}`, `"dependencies":{"a":"workspace:*"}`)
	pnpmLink["pnpm-workspace.yaml"] = "packages:\n  - packages/*\n  - apps/*\nlinkWorkspacePackages: true\n"
	pnpmRC := diamond(`{"name":"root","private":true,"packageManager":"pnpm@9.15.0"}`,
		`"dependencies":{"b":"*","c":"^1.0.0"}`, `"devDependencies":{"d":"1.0.0"}`, `"optionalDependencies":{"d":"~1.0.0"}`, `"dependencies":{"a":"*"}`)
	pnpmRC["pnpm-workspace.yaml"] = "packages:\n  - packages/*\n  - apps/*\n"
	pnpmRC[".npmrc"] = "link-workspace-packages=true\n"
	pnpmStrict := diamond(`{"name":"root","private":true,"packageManager":"pnpm@9.15.0"}`,
		`"dependencies":{"b":"*","c":"^1.0.0","d":"file:../d"}`, `"devDependencies":{"d":"link:../d"}`, `"dependencies":{"d":"catalog:"}`, `"dependencies":{"a":"workspace:*"}`)
	pnpmStrict["pnpm-workspace.yaml"] = "packages:\n  - packages/*\n  - apps/*\ncatalog:\n  d: ^1\n"
	standard := func(root string) map[string]string {
		return diamond(root,
			`"dependencies":{"b":"*","c":"^1.0.0"},"peerDependencies":{"web":"*"}`,
			`"devDependencies":{"d":"1.0.0"}`,
			`"optionalDependencies":{"d":"~1.0.0","lodash":"^4"},"peerDependencies":{"b":"^1"}`,
			`"dependencies":{"a":"workspace:*"}`)
	}
	berry := standard(withPM("yarn@4.5.0"))
	berry["packages/a/package.json"] = pkg("a", `"dependencies":{"b":"workspace:^2","c":"link:../c","x":"portal:../x"}`)
	berry["packages/b/package.json"] = pkg("b", `"dependencies":{"d":"patch:d@1.0.0#x.patch","dd":"npm:d@1.0.0"},"devDependencies":{"d":"workspace:*"}`)
	specs := map[string]string{
		"package.json":                `{"name":"r","packageManager":"npm@10.9.0","workspaces":{"packages":["!p/c","p/*","q/**","!q/x/**"]}}`,
		"p/a/package.json":            `{"name":"a","version":"1.0.0","peerDependencies":{"b":"^1"},"optionalDependencies":{"e":"*"},"dependencies":{"b":"0.0.0","c":"*","d":"latest","f":"npm:f@1.0.0","g":"~1.2.0","h":">=1.0.0 <2.0.0","i":"1.x","j":"1.0.0 - 1.5.0","k":"^1.0.0 || ^2.0.0","l":"^1.0.0","m":"github:x/m","n":"git+https://x/n.git","o":"user/o","s":"foo","t":"","u":"file:../zz","v":"link:../v","w":">1.0.0","y":"http://x/y.tgz","r":"*"}}`,
		"p/b/package.json":            `{"name":"b"}`,
		"p/c/package.json":            `{"name":"c","version":"1.0.0"}`,
		"p/d/package.json":            `{"name":"d","version":"1.0.0"}`,
		"p/e/package.json":            `{"name":"e","version":"1.0.0"}`,
		"p/f/package.json":            `{"name":"f","version":"1.0.0"}`,
		"p/g/package.json":            `{"name":"g","version":"1.2.5"}`,
		"p/h/package.json":            `{"name":"h","version":"1.0.0"}`,
		"p/i/package.json":            `{"name":"i","version":"1.0.0"}`,
		"p/j/package.json":            `{"name":"j","version":"1.0.0"}`,
		"p/k/package.json":            `{"name":"k","version":"1.0.0"}`,
		"p/l/package.json":            `{"name":"l","version":"1.1.0-beta.1"}`,
		"p/m/package.json":            `{"name":"m","version":"1.0.0"}`,
		"p/n/package.json":            `{"name":"n","version":"1.0.0"}`,
		"p/o/package.json":            `{"name":"o","version":"1.0.0"}`,
		"p/s/package.json":            `{"name":"s","version":"1.0.0"}`,
		"p/t/package.json":            `{"name":"t","version":"1.0.0"}`,
		"p/u/package.json":            `{"name":"u","version":"1.0.0"}`,
		"p/v/package.json":            `{"name":"v","version":"1.0.0"}`,
		"p/w/package.json":            `{"name":"w","version":"1.0.0"}`,
		"p/y/package.json":            `{"name":"y","version":"1.0.0"}`,
		"q/x/y/package.json":          `{"name":"xy"}`,
		"q/z/w/package.json":          `{"name":"zw"}`,
		"q/zz/package.json":           `{"name":"zz"}`,
		"q/node_modules/package.json": `{"name":"nm"}`,
	}
	specPaths := map[string]string{"xy": "", "zw": "q/z/w", "zz": "q/zz"}
	for _, n := range []string{"a", "b", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "s", "t", "u", "v", "w", "y"} {
		specPaths[n] = "p/" + n
	}
	delete(specPaths, "xy")
	return []fixture{
		{name: "npm", files: standard(npmRoot), manager: "npm", paths: diamondPaths, closure: diamondClosure},
		{name: "yarn", files: standard(withPM("yarn@1.22.22")), manager: "yarn", paths: diamondPaths, closure: diamondClosure},
		{name: "berry", files: berry, manager: "berry", paths: diamondPaths, closure: map[string][]string{"a": {"b", "c", "d"}, "b": nil, "c": {"d"}, "web": {"a", "b", "c", "d"}}},
		{name: "bun", files: standard(withPM("bun@1.1.0")), manager: "bun", paths: diamondPaths, closure: diamondClosure},
		{name: "pnpm", files: pnpm, manager: "pnpm", paths: diamondPaths, closure: diamondClosure},
		{name: "pnpm-link", files: pnpmLink, manager: "pnpm", paths: diamondPaths, closure: diamondClosure},
		{name: "pnpm-npmrc", files: pnpmRC, manager: "pnpm", paths: diamondPaths, closure: diamondClosure},
		{name: "pnpm-strict", files: pnpmStrict, manager: "pnpm", paths: diamondPaths, closure: map[string][]string{"a": nil, "b": nil, "c": nil, "d": nil, "web": {"a"}}},
		{name: "specifiers", files: specs, manager: "npm", paths: specPaths, closure: map[string][]string{"a": {"d", "e", "g", "h", "i", "j", "k", "o", "s", "t", "u", "v"}}},
	}
}

func write(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
