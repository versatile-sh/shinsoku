package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"os"
)

// Single reads the root package.json of a repository that is one package: its package manager and its scripts; ok is
// false when root has no package.json.
func Single(root string) (manager string, scripts map[string]string, ok bool, err error) {
	return Reader{}.Single(root)
}

// Single is the package Single under the options of r.
func (r Reader) Single(root string) (manager string, scripts map[string]string, ok bool, err error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return "", nil, false, err
	}
	defer dir.Close()
	return r.single(dir.FS())
}

func (r Reader) single(fsys iofs.FS) (string, map[string]string, bool, error) {
	data, err := iofs.ReadFile(fsys, "package.json")
	if errors.Is(err, iofs.ErrNotExist) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, err
	}
	var top manifest
	if err := json.Unmarshal(data, &top); err != nil {
		return "", nil, false, fmt.Errorf("package.json: %w", err)
	}
	if !r.AnyManager && declared(fsys, top) == "" {
		return "", nil, false, errors.New(`package.json names no package manager and there is no lockfile (fix: add "packageManager": "npm@10.9.0", or the manager and version you use)`)
	}
	manager, err := r.detect(fsys, top, false)
	if err != nil {
		return "", nil, false, err
	}
	return manager, scripts(top.Scripts), true, nil
}

func declared(fsys iofs.FS, top manifest) string {
	name, _ := splitManager(top.Manager)
	if name == "" {
		name, _ = devEngines(top.DevEngines)
	}
	if name == "" {
		name = fromLockfile(fsys, false)
	}
	return name
}
