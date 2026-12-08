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
