package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/core/filter"
	"github.com/versatile-sh/shinsoku/lockfile"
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

func affectedPackages(ctx context.Context, w port.Workspace, always []string, env Env, changes filter.Changes, future port.FutureFlags) (map[string]string, []string, error) {
	a, err := affectedIn(ctx, w, always, env, changes, false, future)
	return a.why, a.notes, err
}

type affectedSet struct {
	why     map[string]string
	reasons map[string][]filter.Reason
	notes   []string
	base    string
	head    string
	shallow bool
	files   []string
	locked  map[string]string
}

func affectedIn(ctx context.Context, w port.Workspace, always []string, env Env, changes filter.Changes, withReasons bool, future port.FutureFlags) (affectedSet, error) {
	base, head := scmRef(env, "BASE"), scmRef(env, "HEAD")
	defaulted := base == ""
	fallback := fallbackBase
	if defaulted {
		base = defaultBase
		if ref, ok := env.lookup("GITHUB_BASE_REF"); ok && ref != "" && future.GithubActionsRemoteBaseRefFallback {
			base, fallback = ref, "origin/"+ref
		}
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
		err = read(fallback)
	}
	switch {
	case errors.Is(err, port.ErrShallow):
		shallow = true
		notes = append(notes, err.Error()+": every package counts as affected (fix: fetch the full history)")
	case err != nil && defaulted:
		return affectedSet{}, badUsage(err.Error() + " (fix: set SHINSOKU_SCM_BASE to the ref to compare with, or fetch main)")
	case err != nil:
		return affectedSet{}, err
	}
	out := affectedSet{why: map[string]string{}, reasons: map[string][]filter.Reason{}, notes: notes, base: from, head: head, shallow: shallow}
	if shallow {
		const why = "shallow clone: the history needed to compare is missing"
		for _, p := range w.Packages {
			out.why[p.Name] = why
			out.reasons[p.Name] = []filter.Reason{{Kind: filter.ReasonShallow, Detail: why}}
		}
		return out, nil
	}
	locked, err := lockedPackages(ctx, env, w)(filter.Range{From: from, To: head}, files)
	if err != nil {
		return affectedSet{}, err
	}
	out.files, out.locked = files, locked
	sel, _, err := filter.Select(w, always, []filter.Selector{{Dependents: true, Range: &filter.Range{From: from, To: head}}},
		func(filter.Range) ([]string, error) { return files, nil },
		func(filter.Range, []string) (map[string]string, error) { return locked, nil })
	if err != nil {
		return affectedSet{}, err
	}
	if !withReasons {
		out.reasons = nil
		out.why, err = filter.Why(w, always, files, locked, sel)
		return out, err
	}
	if out.reasons, err = filter.Reasons(w, always, files, locked, sel); err != nil {
		return affectedSet{}, err
	}
	if lock := slices.IndexFunc(files, func(f string) bool { return slices.Contains(lockfile.Files, f) }); lock >= 0 {
		for _, rs := range out.reasons {
			for i := range rs {
				if rs[i].Kind == filter.ReasonLockfile {
					rs[i].File = files[lock]
				}
			}
		}
	}
	for n, rs := range out.reasons {
		out.why[n] = filter.Summary(rs)
	}
	return out, nil
}
