package plan

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
)

// Expand turns each Script step of g into one step per workspace package with that script, named package#task,
// run by the package manager in the package directory; its inputs and outputs are globs of the package.
func Expand(g port.Gate, w port.Workspace) (port.Gate, error) {
	scripts := map[string]bool{}
	for _, s := range g.Steps {
		if s.Script {
			scripts[s.ID] = true
		}
	}
	if len(scripts) == 0 {
		return g, nil
	}
	out := g
	out.Steps = nil
	for _, s := range g.Steps {
		if !s.Script {
			s.Needs = expandNeeds(s.Needs, scripts, w, nil)
			out.Steps = append(out.Steps, s)
			continue
		}
		for _, p := range w.Packages {
			if _, ok := p.Scripts[s.ID]; !ok {
				continue
			}
			out.Steps = append(out.Steps, packageStep(s, p, w.Manager, scripts))
		}
	}
	if len(out.Steps) == 0 {
		return port.Gate{}, invalid(g.Name, "", "has no workspace package with a script named "+strings.Join(slices.Sorted(maps.Keys(scripts)), " or "), "add the script to a package.json, or give the task a command")
	}
	if err := Validate(out); err != nil {
		return port.Gate{}, err
	}
	return out, nil
}

func packageStep(s port.Step, p port.Package, manager string, scripts map[string]bool) port.Step {
	t := s
	t.ID = p.Name + "#" + s.ID
	t.Script = false
	t.Package = p.Name
	t.Dir = path.Join(p.Dir, s.Dir)
	t.Run = []string{runScript(manager, s.ID)}
	t.Needs = expandNeeds(s.Needs, scripts, port.Workspace{}, &p)
	t.Inputs = inPackage(p.Dir, s.Inputs)
	if s.OutputsSet {
		t.Outputs = inPackage(p.Dir, s.Outputs)
	}
	return t
}

func expandNeeds(needs []string, scripts map[string]bool, w port.Workspace, own *port.Package) []string {
	var out []string
	for _, n := range needs {
		switch {
		case !scripts[n]:
			out = append(out, n)
		case own != nil:
			if _, ok := own.Scripts[n]; ok {
				out = append(out, own.Name+"#"+n)
			}
		default:
			for _, p := range w.Packages {
				if _, ok := p.Scripts[n]; ok {
					out = append(out, p.Name+"#"+n)
				}
			}
		}
	}
	return out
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

func shellWord(s string) string {
	safe := s != "" && !strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(":._-/@", r))
	})
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Named returns the ids of g a task name on the command line means: the step of that id, or else every
// package#name of a workspace task; empty when none.
func Named(g port.Gate, name string) []string {
	if slices.ContainsFunc(g.Steps, func(s port.Step) bool { return s.ID == name }) {
		return []string{name}
	}
	var out []string
	for _, s := range g.Steps {
		if s.Package != "" && s.ID == s.Package+"#"+name {
			out = append(out, s.ID)
		}
	}
	return out
}
