package plan

import (
	"fmt"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
)

// AffectInputs returns the globs a change is matched against for s: its directory when s uses the default files, and its inputs with the turbo tokens resolved.
// An unknown $TURBO_ token, and .. after $TURBO_ROOT$/, are errors.
func AffectInputs(s port.Step) ([]string, error) {
	var out []string
	if s.DefaultInputs || slices.Contains(s.Inputs, port.TurboDefault) {
		out = append(out, coverDir(s.Dir))
	}
	for _, g := range s.Inputs {
		switch {
		case g == port.TurboDefault:
			continue
		case strings.HasPrefix(g, port.TurboRoot) || strings.HasPrefix(g, "!"+port.TurboRoot):
			body, err := rootBody(g)
			if err != nil {
				return nil, err
			}
			out = append(out, body)
		case strings.Contains(g, "$TURBO_"):
			return nil, fmt.Errorf("%q is an unknown $TURBO_ token", g)
		default:
			out = append(out, g)
		}
	}
	return out, nil
}

func packageInputs(dir string, globs []string) ([]string, bool, error) {
	if globs == nil {
		return nil, true, nil
	}
	out := make([]string, 0, len(globs))
	defaults := false
	for _, g := range globs {
		switch {
		case g == port.TurboDefault:
			defaults = true
			out = append(out, g)
		case strings.HasPrefix(g, port.TurboRoot) || strings.HasPrefix(g, "!"+port.TurboRoot):
			body, err := rootBody(g)
			if err != nil {
				return nil, false, err
			}
			out = append(out, body)
		case strings.Contains(g, "$TURBO_"):
			return nil, false, fmt.Errorf("%q is an unknown $TURBO_ token", g)
		default:
			if hasDotDot(g) {
				return nil, false, fmt.Errorf("%q reaches outside the package through a parent folder", g)
			}
			out = append(out, inPackage(dir, []string{g})[0])
		}
	}
	return out, defaults, nil
}

func rootBody(g string) (string, error) {
	neg := strings.HasPrefix(g, "!")
	body := strings.TrimPrefix(strings.TrimPrefix(g, "!"), port.TurboRoot)
	body = strings.TrimPrefix(body, "./")
	if body == "" || strings.HasPrefix(body, "/") || hasDotDot(body) {
		return "", fmt.Errorf("%q reaches outside the repository with .. or is empty", g)
	}
	if neg {
		body = "!" + body
	}
	return body, nil
}

func hasDotDot(g string) bool {
	body := strings.TrimPrefix(strings.TrimPrefix(g, "!"), "./")
	return slices.Contains(strings.Split(strings.TrimSuffix(body, "/"), "/"), "..")
}

func coverDir(dir string) string {
	if dir == "" || dir == "." {
		return "**"
	}
	return strings.TrimSuffix(dir, "/") + "/**"
}

func packageDeferred(dir string, in []port.DeferredInput) ([]port.DeferredInput, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]port.DeferredInput, 0, len(in))
	for _, d := range in {
		if d.Mode == port.DeferDependencyOutputs {
			out = append(out, d)
			continue
		}
		globs, defaults, err := packageInputs(dir, d.Globs)
		if err != nil {
			return nil, err
		}
		if defaults {
			return nil, fmt.Errorf("%q is not a file glob", port.TurboDefault)
		}
		out = append(out, port.DeferredInput{Mode: d.Mode, Globs: globs})
	}
	return out, nil
}

// DependencyOutputs resolves each dependencyOutputs input of g into one entry per selected need, holding that need's
// outputs and the globs placed in its directory; a gate without workspace packages calls it, Expand does it itself.
func DependencyOutputs(g port.Gate) (port.Gate, error) {
	return dependencyOutputs(g, func(port.Step) string { return "" })
}

func dependencyOutputs(g port.Gate, dirOf func(port.Step) string) (port.Gate, error) {
	byID := make(map[string]port.Step, len(g.Steps))
	for _, s := range g.Steps {
		byID[s.ID] = s
	}
	out := g
	out.Steps = slices.Clone(g.Steps)
	for i, s := range out.Steps {
		if !slices.ContainsFunc(s.Deferred, func(d port.DeferredInput) bool { return d.Mode == port.DeferDependencyOutputs && d.Outputs == nil }) {
			continue
		}
		var deferred []port.DeferredInput
		for _, d := range s.Deferred {
			if d.Mode != port.DeferDependencyOutputs || d.Outputs != nil {
				deferred = append(deferred, d)
				continue
			}
			more, err := fromNeeds(g.Name, s, d, byID, dirOf)
			if err != nil {
				return port.Gate{}, err
			}
			deferred = append(deferred, more...)
		}
		out.Steps[i].Deferred = deferred
	}
	return out, nil
}

func fromNeeds(gate string, s port.Step, d port.DeferredInput, byID map[string]port.Step, dirOf func(port.Step) string) ([]port.DeferredInput, error) {
	from := d.From
	if len(from) == 0 {
		from = s.Needs
	}
	var out []port.DeferredInput
	for _, id := range from {
		need, ok := byID[id]
		if !ok || !slices.Contains(s.Needs, id) {
			return nil, invalid(gate, s.ID, fmt.Sprintf("takes dependencyOutputs from %q, which is not one of its dependsOn tasks", id), "add it to dependsOn, or name a task dependsOn already holds")
		}
		if len(need.Outputs) == 0 {
			return nil, invalid(gate, s.ID, fmt.Sprintf("takes dependencyOutputs from %q, which declares no outputs", id), "declare outputs on "+id+", or leave it out of from")
		}
		globs, defaults, err := packageInputs(dirOf(need), d.Globs)
		if err != nil || defaults {
			return nil, invalid(gate, s.ID, fmt.Sprintf("has dependencyOutputs globs %q that are not file globs inside %s", d.Globs, id), "write globs relative to the package of the task the outputs come from")
		}
		out = append(out, port.DeferredInput{Mode: d.Mode, Globs: globs, From: []string{id}, Outputs: slices.Clone(need.Outputs)})
	}
	return out, nil
}
