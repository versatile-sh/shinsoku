package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/core/filter"
	"github.com/versatile-sh/shinsoku/port"
)

var affectedOption = option{[]string{"affected"}, "", "select the packages with changes, and the packages that depend on them: --filter=...[main...HEAD] plus staged, unstaged\nand untracked files; SHINSOKU_SCM_BASE and SHINSOKU_SCM_HEAD (or TURBO_SCM_BASE and TURBO_SCM_HEAD) name the refs;\nwith --filter, only the packages both choose"}

const (
	defaultBase  = "main"
	fallbackBase = "origin/main"
)

func scmRef(env Env, name string) string {
	for _, prefix := range []string{"SHINSOKU_SCM_", "TURBO_SCM_"} {
		for _, kv := range slices.Backward(env.Environ) {
			if v, ok := strings.CutPrefix(kv, prefix+name+"="); ok && v != "" {
				return v
			}
		}
	}
	return ""
}

func affectedPackages(ctx context.Context, w port.Workspace, always []string, env Env, changes filter.Changes) (map[string]string, []string, error) {
	base, head := scmRef(env, "BASE"), scmRef(env, "HEAD")
	defaulted := base == ""
	if defaulted {
		base = defaultBase
	}
	var files []string
	var notes []string
	shallow := false
	from := base
	read := func(ref string) error {
		var err error
		from = ref
		files, err = changes(filter.Range{From: ref, To: head})
		return err
	}
	err := read(base)
	if err != nil && defaulted && !errors.Is(err, port.ErrShallow) {
		err = read(fallbackBase)
	}
	switch {
	case errors.Is(err, port.ErrShallow):
		shallow = true
		notes = append(notes, err.Error()+": every package counts as affected (fix: fetch the full history)")
	case err != nil && defaulted:
		return nil, nil, badUsage(err.Error() + " (fix: set SHINSOKU_SCM_BASE to the ref to compare with, or fetch main)")
	case err != nil:
		return nil, nil, err
	}
	names := make([]string, len(w.Packages))
	for i, p := range w.Packages {
		names[i] = p.Name
	}
	if shallow {
		out := map[string]string{}
		for _, n := range names {
			out[n] = "shallow clone: the history needed to compare is missing"
		}
		return out, notes, nil
	}
	locked, err := lockedPackages(ctx, env, w)(filter.Range{From: from, To: head}, files)
	if err != nil {
		return nil, nil, err
	}
	sel, _, err := filter.Select(w, always, []filter.Selector{{Dependents: true, Range: &filter.Range{From: from, To: head}}},
		func(filter.Range) ([]string, error) { return files, nil },
		func(filter.Range, []string) (map[string]string, error) { return locked, nil })
	if err != nil {
		return nil, nil, err
	}
	why, err := filter.Why(w, always, files, locked, sel)
	return why, notes, err
}
