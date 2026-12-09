package prune

import (
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/lockfile"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/workspace"
)

// JSONDir is the folder --docker writes for the install layer: the manifests, the workspace files and the lockfile.
const JSONDir = "json"

// JSOptions says what to prune from the JS workspace at Root into Out: the Targets and the workspace packages they
// depend on, without the dev-only ones when Production is set; Ignored drops files git ignores; Workspace reads the workspace.
type JSOptions struct {
	Root        string
	Out         string
	Targets     []string
	ConfigFiles []string
	Ignored     func(rels []string) ([]string, error)
	Docker      bool
	Production  bool
	Workspace   workspace.Reader
}

// JSResult is what was written: the kept packages, the lockfile name, and the files of the full tree and of json/.
type JSResult struct {
	Packages []string
	Lockfile string
	Full     []string
	JSON     []string
}

var (
	installFiles = []string{".npmrc", ".yarnrc.yml", "bunfig.toml"}
	installDirs  = []string{".yarn/plugins", ".yarn/releases", ".yarn/patches"}
	sourceFiles  = []string{".gitignore", ".gitattributes"}
)

const pnpmWorkspace = "pnpm-workspace.yaml"

// PruneJS writes the part of a JS workspace the targets need, with the lockfile cut down to it; with Docker, Out holds
// json/ (what the install needs), full/ (the whole pruned tree) and the lockfile.
func PruneJS(o JSOptions) (JSResult, error) {
	switch {
	case !filepath.IsAbs(o.Root) || !filepath.IsAbs(o.Out):
		return JSResult{}, fmt.Errorf("%w: root %q and out %q must be absolute paths", ErrInvalid, o.Root, o.Out)
	case len(o.Targets) == 0:
		return JSResult{}, fmt.Errorf("%w: no package to prune for (fix: name at least one workspace package)", ErrInvalid)
	}
	if err := checkOut(o.Out); err != nil {
		return JSResult{}, err
	}
	src, err := os.OpenRoot(o.Root)
	if err != nil {
		return JSResult{}, err
	}
	defer src.Close()
	w, ok, err := o.Workspace.Load(o.Root)
	if err != nil {
		return JSResult{}, err
	}
	if !ok {
		return JSResult{}, fmt.Errorf("%w: %s holds no JS workspace (fix: run from the workspace root)", ErrInvalid, o.Root)
	}
	keep, err := keepJS(src.FS(), w, o.Targets, o.Production)
	if err != nil {
		return JSResult{}, err
	}
	pruned, err := lockfile.Prune(src.FS(), w.Manager, w, keep)
	if err != nil {
		return JSResult{}, err
	}
	full, manifests, err := jsFiles(src.FS(), o, w, keep, pruned)
	if err != nil {
		return JSResult{}, err
	}
	for dir, data := range pruned.Manifests {
		rel := path.Join(dir, "package.json")
		full[rel], manifests[rel] = data, data
	}
	for rel, data := range pruned.Root {
		full[rel], manifests[rel] = data, data
	}
	res := JSResult{Packages: keep, Lockfile: pruned.Name, Full: slices.Sorted(maps.Keys(full)), JSON: slices.Sorted(maps.Keys(manifests))}
	if err := os.Mkdir(o.Out, 0o750); err != nil && !errors.Is(err, iofs.ErrExist) {
		return JSResult{}, err
	}
	top := map[string][]byte{pruned.Name: pruned.Data}
	if data, ok := full[pnpmWorkspace]; ok {
		top[pnpmWorkspace] = data
	}
	if !o.Docker {
		maps.Copy(full, top)
		return res, emit(src, o.Out, full)
	}
	manifests[pruned.Name] = pruned.Data
	res.JSON = append(res.JSON, pruned.Name)
	slices.Sort(res.JSON)
	if err := emit(src, o.Out, top); err != nil {
		return JSResult{}, err
	}
	if err := emit(src, filepath.Join(o.Out, JSONDir), manifests); err != nil {
		return JSResult{}, err
	}
	return res, emit(src, filepath.Join(o.Out, FullDir), full)
}

func keepJS(fsys iofs.FS, w port.Workspace, targets []string, production bool) ([]string, error) {
	byName := map[string]port.Package{}
	for _, p := range w.Packages {
		byName[p.Name] = p
	}
	seen := map[string]bool{}
	var visit func(name string) error
	visit = func(name string) error {
		if seen[name] {
			return nil
		}
		p, ok := byName[name]
		if !ok {
			return fmt.Errorf("%w: no workspace package is named %q (fix: name a package that shinsoku ls --packages lists)", ErrInvalid, name)
		}
		seen[name] = true
		deps := p.Deps
		if production {
			prod, err := productionDeps(fsys, p.Dir)
			if err != nil {
				return err
			}
			deps = slices.DeleteFunc(slices.Clone(deps), func(d string) bool { return !prod[d] })
		}
		for _, d := range deps {
			if err := visit(d); err != nil {
				return err
			}
		}
		return nil
	}
	for _, t := range targets {
		if err := visit(t); err != nil {
			return nil, err
		}
	}
	return slices.Sorted(maps.Keys(seen)), nil
}

func productionDeps(fsys iofs.FS, dir string) (map[string]bool, error) {
	var mf map[string]json.RawMessage
	if err := readJSON(fsys, path.Join(dir, "package.json"), &mf); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, group := range []string{"dependencies", "optionalDependencies", "peerDependencies"} {
		var deps map[string]json.RawMessage
		if json.Unmarshal(mf[group], &deps) == nil {
			for name := range deps {
				out[name] = true
			}
		}
	}
	return out, nil
}

func readJSON(fsys iofs.FS, rel string, v any) error {
	data, err := iofs.ReadFile(fsys, rel)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", rel, err)
	}
	return nil
}

func jsFiles(fsys iofs.FS, o JSOptions, w port.Workspace, keep []string, pruned lockfile.Pruned) (map[string][]byte, map[string][]byte, error) {
	out, err := filepath.Rel(o.Root, o.Out)
	if err != nil {
		return nil, nil, err
	}
	out = filepath.ToSlash(out)
	pkgDirs := map[string]bool{}
	for _, p := range w.Packages {
		pkgDirs[p.Dir] = true
	}
	var found []string
	manifests := map[string][]byte{"package.json": nil}
	for _, p := range w.Packages {
		if !slices.Contains(keep, p.Name) {
			continue
		}
		manifests[path.Join(p.Dir, "package.json")] = nil
		err := iofs.WalkDir(fsys, p.Dir, func(rel string, d iofs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if rel != p.Dir && (d.Name() == "node_modules" || d.Name() == ".git" || rel == out || pkgDirs[rel]) {
					return iofs.SkipDir
				}
				return nil
			}
			if d.Type().IsRegular() {
				found = append(found, rel)
			}
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}
	if o.Ignored != nil {
		ignored, err := o.Ignored(found)
		if err != nil {
			return nil, nil, err
		}
		skip := make(map[string]bool, len(ignored))
		for _, rel := range ignored {
			skip[rel] = true
		}
		found = slices.DeleteFunc(found, func(rel string) bool {
			return skip[rel] && path.Base(rel) != "package.json"
		})
	}
	full := map[string][]byte{}
	for _, rel := range found {
		full[rel] = nil
	}
	install, err := installSet(fsys, w.Manager, pruned.Patches)
	if err != nil {
		return nil, nil, err
	}
	for _, rel := range install {
		full[rel], manifests[rel] = nil, nil
	}
	for _, rel := range slices.Concat(sourceFiles, o.ConfigFiles, []string{"package.json"}) {
		if isFile(fsys, rel) {
			full[rel] = nil
		}
	}
	return full, manifests, nil
}

func installSet(fsys iofs.FS, manager string, pnpmPatches []string) ([]string, error) {
	var out []string
	for _, rel := range append(slices.Clone(installFiles), pnpmWorkspace) {
		if isFile(fsys, rel) {
			out = append(out, rel)
		}
	}
	for _, dir := range installDirs {
		err := iofs.WalkDir(fsys, dir, func(rel string, d iofs.DirEntry, err error) error {
			if errors.Is(err, iofs.ErrNotExist) {
				return iofs.SkipAll
			}
			if err != nil {
				return err
			}
			if d.Type().IsRegular() {
				out = append(out, rel)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if manager == workspace.PNPM {
		patches, err := cleanPatches(pnpmPatches)
		if err != nil {
			return nil, err
		}
		for _, rel := range patches {
			if !isFile(fsys, rel) {
				return nil, fmt.Errorf("%w: the lockfile names the patch %s and it is missing (fix: restore it, or run pnpm patch-commit again)", ErrInvalid, rel)
			}
		}
		return append(out, patches...), nil
	}
	patches, err := patchFiles(fsys)
	if err != nil {
		return nil, err
	}
	for _, rel := range patches {
		if isFile(fsys, rel) {
			out = append(out, rel)
		}
	}
	return out, nil
}

func patchFiles(fsys iofs.FS) ([]string, error) {
	var root struct {
		Patched map[string]string `json:"patchedDependencies"`
	}
	if err := readJSON(fsys, "package.json", &root); err != nil {
		return nil, err
	}
	return cleanPatches(slices.Collect(maps.Values(root.Patched)))
}

func cleanPatches(paths []string) ([]string, error) {
	var out []string
	for _, p := range paths {
		p = path.Clean(filepath.ToSlash(p))
		if p == ".." || strings.HasPrefix(p, "../") || path.IsAbs(p) {
			return nil, fmt.Errorf("%w: patch %s is outside the workspace (fix: keep patches under the workspace root)", ErrInvalid, p)
		}
		out = append(out, p)
	}
	return out, nil
}

func isFile(fsys iofs.FS, rel string) bool {
	info, err := iofs.Stat(fsys, rel)
	return err == nil && info.Mode().IsRegular()
}

func emit(src *os.Root, out string, files map[string][]byte) error {
	if err := os.Mkdir(out, 0o750); err != nil && !errors.Is(err, iofs.ErrExist) {
		return err
	}
	dst, err := os.OpenRoot(out)
	if err != nil {
		return err
	}
	defer dst.Close()
	var copies []string
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		if files[rel] == nil {
			copies = append(copies, rel)
		}
	}
	if _, err := copyFiles(src, dst, copies); err != nil {
		return err
	}
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		name := filepath.FromSlash(rel)
		data := files[rel]
		if data == nil {
			continue
		}
		if err := dst.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		w, err := dst.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			_ = w.Close()
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
	}
	return nil
}
