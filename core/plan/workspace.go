package plan

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
)

// Expand turns each Script step into package#task steps, run by the package manager in the package directory; needs
// are same-package tasks, ^task or package#task, and a package without the script passes on what its needs reach.
func Expand(g port.Gate, w port.Workspace) (port.Gate, error) {
	return expand(g, w, false)
}

// ExpandSingle is Expand for a repository that is one package with these root scripts: a task is named without a
// package, runs in the root, ^task needs nothing and package#task is refused.
func ExpandSingle(g port.Gate, manager string, scripts map[string]string) (port.Gate, error) {
	return expand(g, port.Workspace{Manager: manager, Packages: []port.Package{{Dir: ".", Scripts: scripts}}}, true)
}

func expand(g port.Gate, w port.Workspace, single bool) (port.Gate, error) {
	x := expander{g: g, w: w, single: single, templates: map[string]port.Step{}, commands: map[string]bool{}, pkgs: map[string]port.Package{}, memo: map[string][]string{}}
	for _, s := range g.Steps {
		if s.Script {
			x.templates[s.ID] = s
		} else {
			x.commands[s.ID] = true
		}
	}
	for _, p := range w.Packages {
		x.pkgs[p.Name] = p
		for _, id := range slices.Sorted(maps.Keys(p.Tasks)) {
			if !p.Tasks[id].Script {
				return port.Gate{}, invalid(g.Name, id, fmt.Sprintf("has a command in the turbo.json of package %s", p.Name), "leave out command: a package file configures the package script of that name")
			}
			if _, root := x.templates[id]; !root {
				x.extra = append(x.extra, id)
			}
		}
	}
	slices.Sort(x.extra)
	x.extra = slices.Compact(x.extra)
	if len(x.templates) == 0 && len(x.extra) == 0 {
		for _, s := range g.Steps {
			if i := slices.IndexFunc(s.Needs, WorkspaceNeed); i >= 0 {
				return port.Gate{}, invalid(g.Name, s.ID, fmt.Sprintf("needs %q, a task of a workspace package, and no task of this file runs a package script", s.Needs[i]), "leave out command on the task the need names, or name a task of this file")
			}
			if i := slices.IndexFunc(s.With, WorkspaceNeed); i >= 0 {
				return port.Gate{}, invalid(g.Name, s.ID, fmt.Sprintf("has with %q, a task of a workspace package, and no task of this file runs a package script", s.With[i]), "leave out command on the task with names, or name a task of this file")
			}
		}
		return g, nil
	}
	out := g
	out.Steps = nil
	for _, s := range g.Steps {
		if !s.Script {
			needs, err := x.needs(s, nil)
			if err != nil {
				return port.Gate{}, err
			}
			s.Needs = needs
			if s.With, err = x.with(s, nil); err != nil {
				return port.Gate{}, err
			}
			out.Steps = append(out.Steps, s)
			continue
		}
		for _, p := range w.Packages {
			tpl, ok := x.tpl(p, s.ID)
			if _, has := p.Scripts[s.ID]; !ok || !has {
				continue
			}
			t, err := x.packageStep(tpl, p)
			if err != nil {
				return port.Gate{}, err
			}
			out.Steps = append(out.Steps, t)
		}
	}
	for _, id := range x.extra {
		for _, p := range w.Packages {
			tpl, ok := x.tpl(p, id)
			if _, has := p.Scripts[id]; !ok || !has {
				continue
			}
			t, err := x.packageStep(tpl, p)
			if err != nil {
				return port.Gate{}, err
			}
			out.Steps = append(out.Steps, t)
		}
	}
	out.Tasks = map[string][]string{}
	for _, task := range slices.Concat(slices.Collect(maps.Keys(x.templates)), x.extra) {
		var ids []string
		strict := x.g.Future.StrictTaskEntrypointSelection && slices.ContainsFunc(w.Packages, func(p port.Package) bool { return x.runs(p, task) })
		for _, p := range w.Packages {
			if strict && !x.runs(p, task) {
				continue
			}
			n, err := x.node(p.Name, task)
			if err != nil {
				return port.Gate{}, err
			}
			for _, id := range n {
				if !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
		}
		out.Tasks[task] = ids
	}
	if len(out.Steps) == 0 && single {
		return port.Gate{}, invalid(g.Name, "", "runs the root package.json, which has no script named "+strings.Join(slices.Sorted(maps.Keys(x.templates)), " or "), "add the script to package.json, or give the task a command")
	}
	if len(out.Steps) == 0 {
		return port.Gate{}, invalid(g.Name, "", "has no workspace package with a script named "+strings.Join(slices.Sorted(maps.Keys(x.templates)), " or "), "add the script to a package.json, or give the task a command")
	}
	out, err := dependencyOutputs(out, func(s port.Step) string { return x.pkgs[s.Package].Dir })
	if err != nil {
		return port.Gate{}, err
	}
	if err := Validate(out); err != nil {
		return port.Gate{}, err
	}
	return out, nil
}

func (x *expander) deferredFrom(id string, in []port.DeferredInput, own *port.Package) ([]port.DeferredInput, error) {
	var out []port.DeferredInput
	for _, d := range in {
		if len(d.From) == 0 {
			out = append(out, d)
			continue
		}
		var ids []string
		for _, f := range d.From {
			more, err := x.need(id, f, own)
			if err != nil {
				return nil, err
			}
			ids = append(ids, more...)
		}
		if len(ids) > 0 {
			d.From = slices.Compact(slices.Sorted(slices.Values(ids)))
			out = append(out, d)
		}
	}
	return out, nil
}

// WorkspaceNeed reports whether a need names a task of a workspace package: ^task or package#task.
func WorkspaceNeed(n string) bool {
	return strings.HasPrefix(n, "^") || strings.Contains(n, "#")
}

type expander struct {
	g         port.Gate
	w         port.Workspace
	templates map[string]port.Step
	extra     []string
	commands  map[string]bool
	pkgs      map[string]port.Package
	memo      map[string][]string
	visiting  []string
	single    bool
}

func (x *expander) id(pkg, task string) string {
	if x.single {
		return task
	}
	return pkg + "#" + task
}

func (x *expander) packageStep(s port.Step, p port.Package) (port.Step, error) {
	t := s
	t.ID = x.id(p.Name, s.ID)
	t.Script = false
	t.Package = p.Name
	t.Dir = path.Join(p.Dir, s.Dir)
	t.Run = []string{runScript(x.w.Manager, s.ID)}
	inputs, defaults, err := packageInputs(p.Dir, s.Inputs)
	if err != nil {
		return port.Step{}, invalid(x.g.Name, s.ID, "has inputs "+err.Error(), "use $TURBO_DEFAULT$, $TURBO_ROOT$/ followed by a glob, or a glob inside the package")
	}
	t.Inputs = inputs
	t.DefaultInputs = defaults
	if t.Deferred, err = packageDeferred(p.Dir, s.Deferred); err != nil {
		return port.Step{}, invalid(x.g.Name, s.ID, "has deferred inputs "+err.Error(), "use $TURBO_ROOT$/ followed by a glob, or a glob inside the package")
	}
	if t.Deferred, err = x.deferredFrom(s.ID, t.Deferred, &p); err != nil {
		return port.Step{}, err
	}
	if s.OutputsSet {
		t.Outputs = inPackage(p.Dir, s.Outputs)
	}
	needs, err := x.needs(s, &p)
	t.Needs = needs
	if err != nil {
		return t, err
	}
	t.With, err = x.with(s, &p)
	return t, err
}

func (x *expander) with(s port.Step, own *port.Package) ([]string, error) {
	var out []string
	self := s.ID
	if own != nil {
		self = x.id(own.Name, s.ID)
	}
	for _, w := range s.With {
		if strings.HasPrefix(w, "^") {
			return nil, invalid(x.g.Name, s.ID, fmt.Sprintf("has with %q, and with names a task of the same package or package#task", w), "remove the ^")
		}
		ids, err := x.need(s.ID, w, own)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if !slices.Contains(out, id) && id != self {
				out = append(out, id)
			}
		}
	}
	return out, nil
}

func (x *expander) needs(s port.Step, own *port.Package) ([]string, error) {
	var out []string
	for _, n := range s.Needs {
		ids, err := x.need(s.ID, n, own)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out, nil
}

func (x *expander) need(from, n string, own *port.Package) ([]string, error) {
	fail := func(problem, fix string) ([]string, error) {
		return nil, invalid(x.g.Name, from, fmt.Sprintf("needs %q, %s", n, problem), fix)
	}
	switch {
	case x.single && strings.HasPrefix(n, "^"):
		return nil, nil
	case x.single && strings.Contains(n, "#"):
		return fail("and the repository is one package, so no task belongs to another package", "name the task without package#")
	case strings.HasPrefix(n, "^"):
		task := n[1:]
		if !x.known(task) {
			return fail(fmt.Sprintf("and %q is not a task without command, which every package runs", task), "name a task of this file that has no command")
		}
		if own == nil {
			return fail("and a task with a command belongs to no package, so it has no dependencies", "name the task without ^, or a package#task")
		}
		var out []string
		for _, d := range own.Deps {
			ids, err := x.node(d, task)
			if err != nil {
				return nil, err
			}
			out = append(out, ids...)
		}
		return out, nil
	case strings.Contains(n, "#"):
		pkg, task, _ := strings.Cut(n, "#")
		if _, ok := x.pkgs[pkg]; !ok {
			return fail(fmt.Sprintf("and no workspace package is named %q", pkg), "use the name field of a workspace package.json")
		}
		if !x.known(task) {
			return fail(fmt.Sprintf("and %q is not a task without command, which every package runs", task), "name a task of this file that has no command")
		}
		return x.node(pkg, task)
	case x.commands[n]:
		return []string{n}, nil
	case own != nil:
		return x.node(own.Name, n)
	}
	var out []string
	for _, p := range x.w.Packages {
		ids, err := x.node(p.Name, n)
		if err != nil {
			return nil, err
		}
		out = append(out, ids...)
	}
	return out, nil
}

func (x *expander) known(task string) bool {
	_, root := x.templates[task]
	return root || slices.Contains(x.extra, task)
}

func (x *expander) tpl(p port.Package, task string) (port.Step, bool) {
	if slices.Contains(p.Without, task) {
		return port.Step{}, false
	}
	if t, ok := p.Tasks[task]; ok {
		return t, true
	}
	t, ok := x.templates[task]
	return t, ok
}

func (x *expander) runs(p port.Package, task string) bool {
	_, defined := x.tpl(p, task)
	_, has := p.Scripts[task]
	return defined && has
}

func (x *expander) node(pkg, task string) ([]string, error) {
	p := x.pkgs[pkg]
	tpl, defined := x.tpl(p, task)
	if !defined {
		return nil, nil
	}
	if _, ok := p.Scripts[task]; ok {
		return []string{x.id(pkg, task)}, nil
	}
	key := pkg + "#" + task
	if ids, ok := x.memo[key]; ok {
		return ids, nil
	}
	if slices.Contains(x.visiting, key) {
		return nil, invalid(x.g.Name, task, "is part of a needs cycle through packages without the script: "+strings.Join(append(x.visiting, key), " -> "), "remove one of these needs")
	}
	x.visiting = append(x.visiting, key)
	ids, err := x.needs(tpl, &p)
	x.visiting = x.visiting[:len(x.visiting)-1]
	if err != nil {
		return nil, err
	}
	x.memo[key] = ids
	return ids, nil
}

func inPackage(dir string, globs []string) []string {
	if globs == nil {
		return nil
	}
	out := make([]string, len(globs))
	for i, g := range globs {
		neg := strings.HasPrefix(g, "!")
		body := path.Join(dir, strings.TrimPrefix(strings.TrimPrefix(g, "!"), "./"))
		if strings.HasSuffix(g, "/") {
			body += "/"
		}
		if neg {
			body = "!" + body
		}
		out[i] = body
	}
	return out
}

var managerCommand = map[string]string{"npm": "npm", "pnpm": "pnpm", "yarn": "yarn", "berry": "yarn", "bun": "bun"}

func runScript(manager, script string) string {
	return fmt.Sprintf("%s run %s", managerCommand[manager], shellWord(script))
}

// WithArgs returns s with args appended, shell-quoted, to each of its commands; a package script run by npm, also the
// root script of a single package, gets them after --.
func WithArgs(s port.Step, args []string) port.Step {
	words := make([]string, len(args))
	for i, a := range args {
		words[i] = shellWord(a)
	}
	tail := strings.Join(words, " ")
	npm := managerCommand["npm"] + " run "
	run := make([]string, len(s.Run))
	for i, c := range s.Run {
		if (s.Package != "" || c == runScript("npm", s.ID)) && strings.HasPrefix(c, npm) {
			c += " --"
		}
		run[i] = c + " " + tail
	}
	s.Run = run
	return s
}

func shellWord(s string) string {
	safe := s != "" && !strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(":._-/@", r))
	})
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Named returns the ids of g a task name on the command line means: the step of that id, or else the steps a
// workspace task runs in every package, through the needs of packages without its script; empty when none.
func Named(g port.Gate, name string) []string {
	if slices.ContainsFunc(g.Steps, func(s port.Step) bool { return s.ID == name }) {
		return []string{name}
	}
	return g.Tasks[name]
}
