package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/versatile-sh/shinsoku/core/affect"
	"github.com/versatile-sh/shinsoku/core/filter"
	"github.com/versatile-sh/shinsoku/port"
)

const needsAffected = "needs an affected task"

func touchedTasks(ctx context.Context, env Env, g port.Gate, files []string, locked map[string]string) (map[string]string, error) {
	sel, err := newWatchSelector(env, g, watchByInputs)
	if err != nil {
		return nil, err
	}
	always, err := affect.Compile(alwaysFiles(env, g))
	if err != nil {
		return nil, err
	}
	why := map[string]string{}
	for _, p := range files {
		if ok, _ := always.Match(p); ok {
			for _, s := range g.Steps {
				why[s.ID] = "global dependency " + p + " changed"
			}
			return why, nil
		}
	}
	hit, all := sel.hit(ctx, files)
	if all {
		for _, s := range g.Steps {
			why[s.ID] = "the changes could not be matched to tasks"
		}
		return why, nil
	}
	for _, s := range g.Steps {
		switch {
		case s.Package != "" && locked[s.Package] != "":
			why[s.ID] = locked[s.Package]
		case hit[s.ID]:
			why[s.ID] = "inputs changed: " + firstMatch(sel, s.ID, files)
		}
	}
	reached := map[string]bool{}
	for _, id := range slices.Collect(maps.Keys(why)) {
		sel.descend(id, reached)
	}
	for _, s := range g.Steps {
		if reached[s.ID] && why[s.ID] == "" {
			why[s.ID] = needsAffected
		}
	}
	return why, nil
}

func firstMatch(sel *watchSelector, id string, files []string) string {
	for _, p := range files {
		if ok, _ := sel.inputs[id].Match(p); ok {
			return p
		}
	}
	return "files of its Go packages"
}

func (x *taskPicker) touched(ctx context.Context, r filter.Range) (map[string]string, error) {
	w, err := x.workspace()
	if err != nil {
		return nil, err
	}
	files, err := repoChanges(ctx, x.env)(r)
	if errors.Is(err, port.ErrShallow) {
		fmt.Fprintf(x.stderr, "shinsoku: %v: every task counts as changed (fix: fetch the full history)\n", err)
		all := map[string]string{}
		for _, s := range x.g.Steps {
			all[s.ID] = "shallow clone"
		}
		return all, nil
	}
	if err != nil {
		return nil, err
	}
	locked, err := lockedPackages(ctx, x.env, w)(r, files)
	if err != nil {
		return nil, err
	}
	return touchedTasks(ctx, x.env, x.g, files, locked)
}

func (x *taskPicker) inputBase(ctx context.Context, s filter.Selector) ([]string, error) {
	var chosen []string
	if s.Name != "" || s.Dir != "" {
		set, err := x.packages(ctx, filter.Selector{Raw: s.Raw, Name: s.Name, Dir: s.Dir})
		if err != nil {
			return nil, err
		}
		chosen = inPackages(x.g, set)
	} else {
		chosen = ids(x.g)
	}
	if s.Range == nil {
		return chosen, nil
	}
	touched, err := x.touched(ctx, *s.Range)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(chosen, func(id string) bool {
		why := touched[id]
		return why == "" || why == needsAffected
	}), nil
}
