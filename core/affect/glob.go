// Package affect matches changed files against globs. Pure.
package affect

import (
	"fmt"
	"path"
	"strings"
)

type pattern struct {
	raw  string
	neg  bool
	segs []string
}

// Patterns is a compiled list of globs; the last pattern that matches a path decides, and a pattern starting with ! excludes.
type Patterns struct {
	list []pattern
}

// Compile parses globs relative to the project root: * and ? inside a segment, ** across segments, a trailing / for a whole folder.
func Compile(globs []string) (Patterns, error) {
	var p Patterns
	for _, g := range globs {
		raw := strings.TrimSpace(g)
		neg := strings.HasPrefix(raw, "!")
		body := strings.TrimPrefix(strings.TrimPrefix(raw, "!"), "./")
		if strings.HasSuffix(body, "/") {
			body += "**"
		}
		if body == "" || strings.HasPrefix(body, "/") {
			return Patterns{}, fmt.Errorf("pattern %q is empty or absolute", g)
		}
		segs := strings.Split(body, "/")
		for _, s := range segs {
			if s == "**" {
				continue
			}
			if _, err := path.Match(s, ""); err != nil {
				return Patterns{}, fmt.Errorf("pattern %q: %w", g, err)
			}
		}
		p.list = append(p.list, pattern{raw: raw, neg: neg, segs: segs})
	}
	return p, nil
}

// Empty reports whether no pattern was given.
func (p Patterns) Empty() bool {
	return len(p.list) == 0
}

// Match reports whether file is included and the pattern that decided, empty when none matched.
func (p Patterns) Match(file string) (bool, string) {
	segs := strings.Split(file, "/")
	in, by := false, ""
	for _, pt := range p.list {
		if matchSegs(pt.segs, segs) {
			in, by = !pt.neg, pt.raw
		}
	}
	return in, by
}

func matchSegs(pat, name []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			rest := pat[1:]
			for i := 0; i <= len(name); i++ {
				if matchSegs(rest, name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		if ok, _ := path.Match(pat[0], name[0]); !ok {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	return len(name) == 0
}

// DefaultAlways are the files that reach every step whatever the gate says: the configuration, the task runners and the tool versions.
var DefaultAlways = []string{
	"shinsoku.yml", "shinsoku.json", "mise.toml", ".mise.toml", "mise.*.toml", ".mise.*.toml", "mise/**", ".mise/**",
	".config/mise.toml", ".config/mise/**", ".tool-versions",
	"Makefile", "GNUmakefile", "makefile", "justfile", ".justfile", "Justfile", "Taskfile.yml", "Taskfile.yaml",
}
