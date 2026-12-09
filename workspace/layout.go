package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"os"
	"path"
	"strings"
)

// Layout is where a workspace keeps its packages: the package manager and the package globs of the root.
type Layout struct {
	Manager string
	Globs   []string
	link    bool
	match   matcher
}

// ReadLayout reads the package globs of the workspace rooted at root; ok is false when root holds no workspace.
func ReadLayout(root string) (Layout, bool, error) { return Reader{}.ReadLayout(root) }

// ReadLayout is the package ReadLayout under the options of r.
func (r Reader) ReadLayout(root string) (Layout, bool, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return Layout{}, false, err
	}
	defer dir.Close()
	return r.readLayout(dir.FS())
}

func (r Reader) readLayout(fsys iofs.FS) (Layout, bool, error) {
	data, err := iofs.ReadFile(fsys, "package.json")
	if errors.Is(err, iofs.ErrNotExist) {
		return Layout{}, false, nil
	}
	if err != nil {
		return Layout{}, false, err
	}
	var top manifest
	if err := json.Unmarshal(data, &top); err != nil {
		return Layout{}, false, fmt.Errorf("package.json: %w", err)
	}
	pnpmFile, pnpmErr := iofs.ReadFile(fsys, "pnpm-workspace.yaml")
	if pnpmErr != nil && !errors.Is(pnpmErr, iofs.ErrNotExist) {
		return Layout{}, false, pnpmErr
	}
	if pnpmErr != nil && len(top.Workspaces) == 0 {
		return Layout{}, false, nil
	}
	l := Layout{link: true}
	if l.Manager, err = r.detect(fsys, top, pnpmErr == nil); err != nil {
		return Layout{}, false, err
	}
	if l.Manager == PNPM {
		l.Globs, l.link, err = pnpmConfig(fsys, pnpmFile)
	} else {
		l.Globs, err = workspaceGlobs(top.Workspaces)
	}
	if err != nil {
		return Layout{}, false, err
	}
	if l.match, err = compile(l.Globs); err != nil {
		return Layout{}, false, err
	}
	return l, true, nil
}

// Covers reports whether a package in dir, slash-separated and relative to the root, is a workspace package.
func (l Layout) Covers(dir string) bool {
	dir = strings.TrimPrefix(path.Clean(dir), "./")
	return dir != "." && l.match.match(dir)
}

// Folder returns the folder a new package of kind (app or package) goes in: the folder of a dir/* glob named
// after the kind (apps, packages), else of the first dir/* glob; ok is false when no glob has that shape.
func (l Layout) Folder(kind string) (string, bool) {
	var first string
	for _, g := range l.Globs {
		g = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(g), "./"), "/")
		dir, ok := strings.CutSuffix(g, "/*")
		if !ok || strings.HasPrefix(g, "!") || strings.ContainsAny(dir, "*?[") {
			continue
		}
		if path.Base(dir) == kind+"s" {
			return dir, true
		}
		if first == "" {
			first = dir
		}
	}
	return first, first != ""
}
