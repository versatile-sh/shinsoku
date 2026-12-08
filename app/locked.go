package app

import (
	"context"
	"errors"
	iofs "io/fs"
	"path"
	"slices"

	"github.com/versatile-sh/shinsoku/core/filter"
	"github.com/versatile-sh/shinsoku/lockfile"
	"github.com/versatile-sh/shinsoku/port"
)

type revisions interface {
	MergeBase(ctx context.Context, dir, from, to string) (string, error)
	FilesAt(ctx context.Context, dir, rev string, names []string) (iofs.FS, error)
}

func lockedPackages(ctx context.Context, env Env, w port.Workspace) filter.Locked {
	return func(r filter.Range, files []string) (map[string]string, error) {
		i := slices.IndexFunc(files, func(f string) bool { return slices.Contains(lockfile.Files, f) })
		if i < 0 {
			return nil, nil
		}
		name := files[i]
		out := map[string]string{}
		changed, err := closureChanges(ctx, env, w, r)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err != nil {
			for _, p := range w.Packages {
				out[p.Name] = name + " changed and the dependency closures cannot be compared: " + err.Error()
			}
			return out, nil
		}
		for _, n := range changed {
			out[n] = "dependencies changed in " + name
		}
		return out, nil
	}
}

func closureChanges(ctx context.Context, env Env, w port.Workspace, r filter.Range) ([]string, error) {
	repo, ok := env.Registry.Repo.(revisions)
	if !ok {
		return nil, errors.New("the repository reader cannot read files at a revision")
	}
	head := r.To
	if head == "" {
		head = "HEAD"
	}
	base, err := repo.MergeBase(ctx, env.Dir, r.From, head)
	if err != nil {
		return nil, err
	}
	before, err := closuresAt(ctx, repo, env.Dir, base, w)
	if err != nil {
		return nil, err
	}
	var after map[string]string
	if r.To == "" {
		after, err = lockfile.Closures(env.Dir, w.Manager, w)
	} else {
		after, err = closuresAt(ctx, repo, env.Dir, r.To, w)
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range w.Packages {
		was, okBefore := before[p.Name]
		is, okAfter := after[p.Name]
		if !okBefore || !okAfter || was != is {
			out = append(out, p.Name)
		}
	}
	return out, nil
}

func closuresAt(ctx context.Context, repo revisions, dir, rev string, w port.Workspace) (map[string]string, error) {
	names := slices.Clone(lockfile.Files)
	for _, p := range w.Packages {
		names = append(names, path.Join(p.Dir, "package.json"))
	}
	fsys, err := repo.FilesAt(ctx, dir, rev, names)
	if err != nil {
		return nil, err
	}
	present := w
	present.Packages = slices.DeleteFunc(slices.Clone(w.Packages), func(p port.Package) bool {
		_, err := iofs.Stat(fsys, path.Join(p.Dir, "package.json"))
		return errors.Is(err, iofs.ErrNotExist)
	})
	return lockfile.ClosuresIn(fsys, w.Manager, present)
}
