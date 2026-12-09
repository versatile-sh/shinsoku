package app

import (
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/versatile-sh/shinsoku/core/filter"
	"github.com/versatile-sh/shinsoku/port"
)

func taskLevel(sels []filter.Selector) bool {
	return slices.ContainsFunc(sels, filter.Selector.TaskLevel)
}

type taskPicker struct {
	env      Env
	g        port.Gate
	stderr   io.Writer
	w        *port.Workspace
	pkgTags  map[string][]string
	needs    map[string][]string
	neededBy map[string][]string
}

func selectTasks(ctx context.Context, env Env, g port.Gate, sels []filter.Selector, stderr io.Writer) ([]string, error) {
	x := &taskPicker{env: env, g: g, stderr: stderr, needs: map[string][]string{}, neededBy: map[string][]string{}}
	for _, s := range g.Steps {
		x.needs[s.ID] = s.Needs
		for _, n := range s.Needs {
			x.neededBy[n] = append(x.neededBy[n], s.ID)
		}
	}
	chosen, dropped, includes := map[string]bool{}, map[string]bool{}, false
	for _, s := range sels {
		ids, err := x.one(ctx, s)
		if err != nil {
			return nil, err
		}
		target := chosen
		if s.Exclude {
			target = dropped
		} else {
			includes = true
		}
		for _, id := range ids {
			target[id] = true
		}
	}
	var out []string
	for _, s := range g.Steps {
		if (chosen[s.ID] || !includes) && !dropped[s.ID] {
			out = append(out, s.ID)
		}
	}
	return out, nil
}

func (x *taskPicker) workspace() (port.Workspace, error) {
	if x.w == nil {
		w, err := loadWorkspace(x.env)
		if err != nil {
			return port.Workspace{}, err
		}
		x.w = &w
	}
	return *x.w, nil
}

func (x *taskPicker) packages(ctx context.Context, s filter.Selector) (map[string]bool, error) {
	w, err := x.workspace()
	if err != nil {
		return nil, err
	}
	names, notes, err := filter.Select(w, alwaysFiles(x.env, x.g), []filter.Selector{s}, repoChanges(ctx, x.env), lockedPackages(ctx, x.env, w))
	if err != nil {
		return nil, filterError(err)
	}
	for _, n := range notes {
		fmt.Fprintln(x.stderr, "shinsoku: "+n)
	}
	set := map[string]bool{}
	for _, n := range names {
		set[n] = true
	}
	return set, nil
}

func (x *taskPicker) tagsOf(pkg string) ([]string, error) {
	if pkg == "" {
		return nil, nil
	}
	if x.pkgTags == nil {
		x.pkgTags = map[string][]string{}
		w, ok, err := x.env.Registry.Workspace.Workspace(x.env.Dir)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, nil
		}
		for _, p := range w.Packages {
			if x.pkgTags[p.Name], err = packageTags(x.env, p); err != nil {
				return nil, err
			}
		}
	}
	return x.pkgTags[pkg], nil
}

func (x *taskPicker) one(ctx context.Context, s filter.Selector) ([]string, error) {
	s.Exclude = false
	byTasks := x.g.Future.FilterUsingTasks && !s.TaskLevel()
	if !s.TaskLevel() && !byTasks {
		set, err := x.packages(ctx, s)
		if err != nil {
			return nil, err
		}
		return inPackages(x.g, set), nil
	}
	base, err := x.base(ctx, s)
	if byTasks {
		base, err = x.inputBase(ctx, s)
	}
	if err != nil {
		return nil, err
	}
	reached := map[string]bool{}
	for _, id := range base {
		reached[id] = true
	}
	for _, id := range base {
		if s.Dependents {
			walkTasks(id, reached, x.neededBy)
		}
		if s.Dependencies {
			walkTasks(id, reached, x.needs)
		}
	}
	if s.ExcludeSelf {
		for _, id := range base {
			delete(reached, id)
		}
	}
	var out []string
	for _, st := range x.g.Steps {
		if reached[st.ID] {
			out = append(out, st.ID)
		}
	}
	return out, nil
}

func (x *taskPicker) base(ctx context.Context, s filter.Selector) ([]string, error) {
	if s.Task != "" {
		if !slices.ContainsFunc(x.g.Steps, func(st port.Step) bool { return st.ID == s.Task }) {
			return nil, badUsage(fmt.Sprintf("--filter %q: no task %s in gate %s", s.Raw, s.Task, x.g.Name))
		}
		return []string{s.Task}, nil
	}
	var within map[string]bool
	if s.Dir != "" || s.Range != nil {
		var err error
		if within, err = x.packages(ctx, filter.Selector{Raw: s.Raw, Dir: s.Dir, Range: s.Range}); err != nil {
			return nil, err
		}
	}
	var out []string
	for _, st := range x.g.Steps {
		if within != nil && !within[st.Package] {
			continue
		}
		tags, err := x.tagsOf(st.Package)
		if err != nil {
			return nil, err
		}
		if slices.Contains(st.Tags, s.Tag) || slices.Contains(tags, s.Tag) {
			out = append(out, st.ID)
		}
	}
	return out, nil
}

func walkTasks(from string, seen map[string]bool, next map[string][]string) {
	for _, n := range next[from] {
		if !seen[n] {
			seen[n] = true
			walkTasks(n, seen, next)
		}
	}
}
