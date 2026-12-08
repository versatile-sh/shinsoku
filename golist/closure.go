package golist

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// Closure is the output of go list -deps -test for some patterns.
type Closure struct {
	packages []Package
	roots    []string
	byPath   map[string]int
}

// ClosureOf lists patterns in dir with go list -deps -test -json.
// Any listing error is returned, never a partial closure. An empty pattern list lists . /...
func ClosureOf(ctx context.Context, r Runner, dir string, patterns []string) (Closure, error) {
	if r == nil {
		return Closure{}, fmt.Errorf("go list -deps -test: no runner")
	}
	out, err := r.Run(ctx, dir, "go", append([]string{"list", "-deps", "-test", "-json"}, orAll(patterns)...)...)
	if err != nil {
		return Closure{}, fmt.Errorf("go list -deps -test: %w", err)
	}
	listed, err := Decode(out)
	if err != nil {
		return Closure{}, fmt.Errorf("go list output unreadable: %w", err)
	}
	c := Closure{byPath: map[string]int{}}
	for _, p := range listed {
		c.byPath[p.ImportPath] = len(c.packages)
		c.roots = append(c.roots, rootOf(p))
		c.packages = append(c.packages, p)
	}
	return c, nil
}

func orAll(patterns []string) []string {
	if len(patterns) == 0 {
		return []string{"./..."}
	}
	return patterns
}

// For returns the packages that running units needs, sorted by import path.
// With no units, it returns every listed package.
func (c Closure) For(units []string) []Package {
	keep := map[string]bool{}
	var add func(path string)
	add = func(path string) {
		if keep[path] {
			return
		}
		keep[path] = true
		if i, ok := c.byPath[path]; ok {
			for _, d := range c.packages[i].Deps {
				add(d)
			}
		}
	}
	for i, p := range c.packages {
		if len(units) == 0 || slices.Contains(units, c.roots[i]) {
			add(p.ImportPath)
		}
	}
	var out []Package
	for _, p := range c.packages {
		if keep[p.ImportPath] {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b Package) int { return strings.Compare(a.ImportPath, b.ImportPath) })
	return out
}

// GeneratedTestMain reports the main package go test generates from the test files.
func GeneratedTestMain(p Package) bool {
	return p.Name == "main" && p.ForTest == "" && strings.HasSuffix(p.ImportPath, ".test")
}

func rootOf(p Package) string {
	if p.ForTest != "" {
		return p.ForTest
	}
	if p.Name == "main" && strings.HasSuffix(p.ImportPath, ".test") {
		return strings.TrimSuffix(p.ImportPath, ".test")
	}
	return Bare(p.ImportPath)
}
