package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/versatile-sh/shinsoku/config/jsonfile"
	"github.com/versatile-sh/shinsoku/port"
)

var packageFileNames = []string{"turbo.json", "turbo.jsonc"}

func packageFiles(env Env, w port.Workspace, file string, root []byte, cfg *port.Config) (port.Workspace, error) {
	if !strings.HasSuffix(file, ".json") && !strings.HasSuffix(file, ".jsonc") {
		return w, nil
	}
	packages := make([]port.Package, len(w.Packages))
	copy(packages, w.Packages)
	for i, p := range packages {
		var found []string
		for _, name := range packageFileNames {
			rel := filepath.Join(p.Dir, name)
			if _, err := os.Stat(filepath.Join(env.Dir, rel)); err == nil {
				found = append(found, rel)
			}
		}
		switch len(found) {
		case 0:
			continue
		case 2:
			return port.Workspace{}, fmt.Errorf("both %s and %s are in package %s, and shinsoku reads one (fix: keep one of them)", found[0], found[1], p.Name)
		}
		data, err := os.ReadFile(filepath.Join(env.Dir, found[0]))
		if err != nil {
			return port.Workspace{}, err
		}
		pc, err := jsonfile.PackageTasks(root, filepath.ToSlash(found[0]), data)
		if err != nil {
			return port.Workspace{}, err
		}
		packages[i].Tasks, packages[i].Without = pc.Tasks, pc.Without
		cfg.Notices = append(cfg.Notices, pc.Notices...)
	}
	w.Packages = packages
	return w, nil
}
