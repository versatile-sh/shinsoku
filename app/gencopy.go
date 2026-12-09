package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/generate"
	"github.com/versatile-sh/shinsoku/gitrepo"
	"github.com/versatile-sh/shinsoku/port"
)

func (o *genOptions) answer(prompts []generate.Prompt) error {
	if len(o.answers) > len(prompts) {
		return badUsage(fmt.Sprintf("--args gives %d answers, and the generator has %d prompts", len(o.answers), len(prompts)))
	}
	for i, a := range o.answers {
		name := prompts[i].Name
		if v, ok := o.values[name]; ok && v != a {
			return badUsage(fmt.Sprintf("--%s %q and --args %q answer the same prompt: give one of them", name, v, a))
		}
		o.values[name] = a
	}
	return nil
}

func remoteSource(s string) bool {
	return strings.Contains(s, "://") || strings.HasPrefix(s, "git@") || strings.HasPrefix(s, "github.com/")
}

func copyPackage(ctx context.Context, env Env, source, name, dest string) ([]generate.File, error) {
	if remoteSource(source) {
		return nil, badUsage(fmt.Sprintf("--copy %s: shinsoku copies a workspace package and fetches no code from the network (fix: clone it, add it to the workspace, then --copy its name)", source))
	}
	w, _, err := env.workspaceFiles().Load(env.Dir)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(w.Packages, func(p port.Package) bool { return p.Name == source || p.Dir == path.Clean(source) })
	if i < 0 {
		return nil, badUsage(fmt.Sprintf("--copy %s: no workspace package has that name or folder (shinsoku ls lists them)", source))
	}
	pkg := w.Packages[i]
	if dest == pkg.Dir || strings.HasPrefix(dest, pkg.Dir+"/") {
		return nil, badUsage(fmt.Sprintf("--destination %s is inside %s, the package being copied (fix: another --destination)", dest, pkg.Dir))
	}
	tracked, err := gitrepo.Repo{}.TrackedFiles(ctx, filepath.Join(env.Dir, filepath.FromSlash(pkg.Dir)))
	if err != nil {
		return nil, badUsage(fmt.Sprintf("--copy reads the files git tracks in %s: %v", pkg.Dir, err))
	}
	root, err := os.OpenRoot(env.Dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var files []generate.File
	manifest := false
	for _, rel := range tracked {
		src := path.Join(pkg.Dir, rel)
		f, err := copiedFile(root, src, path.Join(dest, rel))
		if errors.Is(err, iofs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if rel == "package.json" {
			if f.Data, err = renamed(f.Data, name); err != nil {
				return nil, badUsage(fmt.Sprintf("%s: %v", src, err))
			}
			manifest = true
		}
		files = append(files, f)
	}
	if !manifest {
		return nil, badUsage(fmt.Sprintf("--copy %s: git tracks no package.json in %s (fix: commit or stage it)", source, pkg.Dir))
	}
	return files, nil
}

func copiedFile(root *os.Root, src, dst string) (generate.File, error) {
	info, err := root.Lstat(src)
	if err != nil {
		return generate.File{}, err
	}
	if !info.Mode().IsRegular() {
		return generate.File{}, badUsage(fmt.Sprintf("--copy copies regular files, and %s is not one (fix: remove it from the package or copy it by hand)", src))
	}
	data, err := root.ReadFile(src)
	if err != nil {
		return generate.File{}, err
	}
	mode := iofs.FileMode(0o644)
	if info.Mode()&0o111 != 0 {
		mode = 0o755
	}
	return generate.File{Path: dst, Data: data, Mode: mode}, nil
}

func renamed(manifest []byte, name string) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(manifest))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, err
		}
		start := dec.InputOffset()
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		if key != "name" {
			continue
		}
		end := dec.InputOffset()
		at := bytes.LastIndex(manifest[start:end], raw)
		if at < 0 {
			return nil, errors.New("cannot locate the name value")
		}
		quoted, _ := json.Marshal(name)
		return slices.Concat(manifest[:int(start)+at], quoted, manifest[end:]), nil
	}
	return nil, errors.New(`no "name" key to rewrite`)
}
