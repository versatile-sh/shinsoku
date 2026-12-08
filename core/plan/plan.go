// Package plan validates a gate and orders its steps into topological waves.
package plan

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/core/affect"
	"github.com/versatile-sh/shinsoku/port"
)

const globFix = "write a path relative to the project root, such as src/** or **/*.go, with every [ closed"

func validID(id string) bool {
	for i := range len(id) {
		c := id[i]
		alnum := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if !alnum && (i == 0 || !strings.ContainsRune(":._#-", rune(c))) {
			return false
		}
	}
	return id != ""
}

func validStepID(s port.Step) bool {
	if s.Package == "" {
		return validID(s.ID) && !strings.Contains(s.ID, "..")
	}
	task, ok := strings.CutPrefix(s.ID, s.Package+"#")
	return ok && validPackage(s.Package) && validID(task) && !strings.Contains(task, "..")
}

func validPackage(name string) bool {
	for _, seg := range strings.Split(strings.TrimPrefix(name, "@"), "/") {
		if seg == "" || seg[0] == '.' || strings.ContainsFunc(seg, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._~-", r))
		}) {
			return false
		}
	}
	return strings.Count(name, "/") <= 1
}

// ValidateFile is Validate for a gate as a configuration file writes it: no id holds a '#', and a need on a
// workspace package (^task or package#task) is left for Expand, which knows the packages and checks persistent needs.
func ValidateFile(g port.Gate) error {
	local := g
	local.Steps = make([]port.Step, len(g.Steps))
	for i, s := range g.Steps {
		if strings.Contains(s.ID, "#") {
			return invalid(g.Name, s.ID, "has a '#' in its id", "remove it; an id is a single task name")
		}
		s.Needs = slices.DeleteFunc(slices.Clone(s.Needs), WorkspaceNeed)
		s.With = slices.DeleteFunc(slices.Clone(s.With), WorkspaceNeed)
		local.Steps[i] = s
	}
	return validate(local, !slices.ContainsFunc(g.Steps, func(s port.Step) bool { return s.Script }))
}

// MergeEnv returns the env of a step under the env of its gate: the step's value wins.
func MergeEnv(gate, step map[string]string) map[string]string {
	if len(gate) == 0 {
		return step
	}
	out := maps.Clone(gate)
	maps.Copy(out, step)
	return out
}

// Validate rejects a gate with no steps, a bad or duplicate id, an empty command, an unknown need, a bad lock or a cycle.
func Validate(g port.Gate) error { return validate(g, true) }

func validate(g port.Gate, persistentNeeds bool) error {
	if len(g.Steps) == 0 {
		return invalid(g.Name, "", "has no steps", "add at least one step under steps:")
	}
	if _, err := affect.Compile(g.Always); err != nil {
		return invalid(g.Name, "", "has a bad always "+err.Error(), globFix)
	}
	index := make(map[string]int, len(g.Steps))
	for i, s := range g.Steps {
		if err := validateStep(g.Name, s); err != nil {
			return err
		}
		if _, dup := index[s.ID]; dup {
			return invalid(g.Name, s.ID, "is defined twice", "give every step a unique id")
		}
		index[s.ID] = i
	}
	for _, s := range g.Steps {
		for _, n := range s.Needs {
			j, ok := index[n]
			if !ok {
				return invalid(g.Name, s.ID, fmt.Sprintf("needs %q, which is not a step of this gate", n), "use one of: "+strings.Join(ids(g.Steps), ", "))
			}
			if n == s.ID {
				return invalid(g.Name, s.ID, "needs itself", "remove it from its own needs")
			}
			if persistentNeeds && g.Steps[j].Persistent {
				return invalid(g.Name, s.ID, fmt.Sprintf("needs %q, a persistent task, which never ends", n), "remove the need; to start them together, list it under with: of the persistent task")
			}
		}
		for _, w := range s.With {
			if _, ok := index[w]; !ok {
				return invalid(g.Name, s.ID, fmt.Sprintf("has with %q, which is not a step of this gate", w), "use one of: "+strings.Join(ids(g.Steps), ", "))
			}
			if w == s.ID {
				return invalid(g.Name, s.ID, "has itself under with", "remove it from its own with")
			}
		}
	}
	if cycle := findCycle(g.Steps, index); len(cycle) > 0 {
		return invalid(g.Name, cycle[0], "is part of a needs cycle: "+strings.Join(cycle, " -> "), "remove one of these needs")
	}
	return nil
}

func validateStep(gate string, s port.Step) error {
	if !validStepID(s) {
		return invalid(gate, s.ID, "has an invalid id", "use letters, digits, '.', '_', ':' and '-', starting with a letter or digit")
	}
	if len(s.Run) == 0 && !s.Script {
		return invalid(gate, s.ID, "has nothing to run", "set run: to a command or a list of commands")
	}
	for _, c := range s.Run {
		if strings.TrimSpace(c) == "" {
			return invalid(gate, s.ID, "has an empty command", "remove the empty entry of run:")
		}
	}
	for _, l := range s.Locks {
		if strings.TrimSpace(l) == "" {
			return invalid(gate, s.ID, "has an empty lock name", "name every lock")
		}
	}
	if s.Interactive && !s.Persistent {
		return invalid(gate, s.ID, "is interactive and not persistent", "set persistent: true, or remove interactive")
	}
	if s.Interruptible && !s.Persistent {
		return invalid(gate, s.ID, "is interruptible and not persistent", "set persistent: true, or remove interruptible")
	}
	if s.Timeout < 0 {
		return invalid(gate, s.ID, "has a negative timeout", "use a positive duration such as 30m")
	}
	if strings.HasPrefix(s.Dir, "/") || slices.Contains(strings.Split(s.Dir, "/"), "..") {
		return invalid(gate, s.ID, fmt.Sprintf("has dir %q outside the project", s.Dir), "use a path relative to the project root, without ..")
	}
	if s.Isolate != "" && s.Isolate != port.IsolateWorktree {
		return invalid(gate, s.ID, fmt.Sprintf("has isolate %q", s.Isolate), "use isolate: worktree, or remove it")
	}
	globs, err := AffectInputs(s)
	if err != nil {
		return invalid(gate, s.ID, "has inputs "+err.Error(), "use $TURBO_DEFAULT$, $TURBO_ROOT$/ followed by a glob, or a glob relative to the package")
	}
	if _, err := affect.Compile(globs); err != nil {
		return invalid(gate, s.ID, "has a bad inputs "+err.Error(), globFix)
	}
	return nil
}

func findCycle(steps []port.Step, index map[string]int) []string {
	const (
		white = iota
		grey
		black
	)
	color := make([]int, len(steps))
	var stack []string
	var visit func(i int) []string
	visit = func(i int) []string {
		color[i] = grey
		stack = append(stack, steps[i].ID)
		for _, n := range steps[i].Needs {
			j := index[n]
			switch color[j] {
			case grey:
				start := slices.Index(stack, n)
				return append(slices.Clone(stack[start:]), n)
			case white:
				if c := visit(j); c != nil {
					return c
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[i] = black
		return nil
	}
	for i := range steps {
		if color[i] == white {
			if c := visit(i); c != nil {
				return c
			}
		}
	}
	return nil
}

// Waves groups a valid gate into waves: a step is in the wave after the deepest of its needs; file order holds inside a wave.
func Waves(g port.Gate) []port.Wave {
	depth := make(map[string]int, len(g.Steps))
	byID := byID(g.Steps)
	var depthOf func(id string) int
	depthOf = func(id string) int {
		if d, ok := depth[id]; ok {
			return d
		}
		d := 0
		for _, n := range byID[id].Needs {
			d = max(d, depthOf(n)+1)
		}
		depth[id] = d
		return d
	}
	var waves []port.Wave
	for _, s := range g.Steps {
		d := depthOf(s.ID)
		for len(waves) <= d {
			waves = append(waves, port.Wave{})
		}
		waves[d].Steps = append(waves[d].Steps, s)
	}
	return waves
}

// Order returns the steps of a valid gate in a topological order that keeps file order wherever the needs allow it.
func Order(g port.Gate) []port.Step {
	done := make(map[string]bool, len(g.Steps))
	out := make([]port.Step, 0, len(g.Steps))
	for len(out) < len(g.Steps) {
		for _, s := range g.Steps {
			if done[s.ID] || !all(s.Needs, done) {
				continue
			}
			done[s.ID] = true
			out = append(out, s)
			break
		}
	}
	return out
}

// Select keeps the steps named in only and every step they need or start with them, transitively, in file order; an empty only keeps the gate.
func Select(g port.Gate, only []string) (port.Gate, error) {
	if len(only) == 0 {
		return g, nil
	}
	byID := byID(g.Steps)
	keep := make(map[string]bool)
	var add func(id string)
	add = func(id string) {
		if keep[id] {
			return
		}
		keep[id] = true
		for _, n := range slices.Concat(byID[id].Needs, byID[id].With) {
			add(n)
		}
	}
	for _, id := range only {
		if _, ok := byID[id]; !ok {
			return port.Gate{}, invalid(g.Name, id, "is not a step of this gate", "use one of: "+strings.Join(ids(g.Steps), ", "))
		}
		add(id)
	}
	out := g
	out.Steps = nil
	for _, s := range g.Steps {
		if keep[s.ID] {
			out.Steps = append(out.Steps, s)
		}
	}
	return out, nil
}

// Only keeps the steps named in only, in file order, without the steps they need: a need left out is dropped from Needs.
func Only(g port.Gate, only []string) (port.Gate, error) {
	byID := byID(g.Steps)
	for _, id := range only {
		if _, ok := byID[id]; !ok {
			return port.Gate{}, invalid(g.Name, id, "is not a step of this gate", "use one of: "+strings.Join(ids(g.Steps), ", "))
		}
	}
	out := g
	out.Steps = nil
	for _, s := range g.Steps {
		if !slices.Contains(only, s.ID) {
			continue
		}
		s.Needs = slices.DeleteFunc(slices.Clone(s.Needs), func(n string) bool { return !slices.Contains(only, n) })
		s.With = slices.DeleteFunc(slices.Clone(s.With), func(n string) bool { return !slices.Contains(only, n) })
		out.Steps = append(out.Steps, s)
	}
	return out, nil
}

func all(ids []string, done map[string]bool) bool {
	for _, id := range ids {
		if !done[id] {
			return false
		}
	}
	return true
}

func byID(steps []port.Step) map[string]port.Step {
	m := make(map[string]port.Step, len(steps))
	for _, s := range steps {
		m[s.ID] = s
	}
	return m
}

func ids(steps []port.Step) []string {
	out := make([]string, len(steps))
	for i, s := range steps {
		out[i] = s.ID
	}
	return out
}

func invalid(gate, step, problem, fix string) error {
	where := fmt.Sprintf("gate %q", gate)
	if step != "" {
		where += fmt.Sprintf(", step %q", step)
	}
	return Error(fmt.Sprintf("%s %s (fix: %s)", where, problem, fix))
}

// Error is a rule broken by a gate; it matches port.ErrInvalid.
type Error string

// Error returns the message, which names the gate, the step and the fix.
func (e Error) Error() string { return string(e) }

// Is makes errors.Is(err, port.ErrInvalid) true.
func (e Error) Is(target error) bool { return target == port.ErrInvalid }

// Persistent returns how many steps of g never end on their own.
func Persistent(g port.Gate) int {
	n := 0
	for _, s := range g.Steps {
		if s.Persistent {
			n++
		}
	}
	return n
}
