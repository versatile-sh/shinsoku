// Package envpat selects environment variables by name patterns: * wildcards and ! exclusions. Pure.
package envpat

import (
	"slices"
	"strings"
)

// StrictBase are the variables a strict-mode step always gets, declared or not.
var StrictBase = []string{"PATH", "SHELL", "SYSTEMROOT"}

// Match reports whether name is selected by patterns: some pattern without a leading ! matches it and no pattern
// with one does. A * matches any run of characters, including none.
func Match(patterns []string, name string) bool {
	selected := false
	for _, p := range patterns {
		if rest, negated := strings.CutPrefix(p, "!"); negated {
			if wild(rest, name) {
				return false
			}
			continue
		}
		if wild(p, name) {
			selected = true
		}
	}
	return selected
}

func wild(pattern, name string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == name
	}
	rest, ok := strings.CutPrefix(name, parts[0])
	if !ok {
		return false
	}
	last := parts[len(parts)-1]
	for _, mid := range parts[1 : len(parts)-1] {
		i := strings.Index(rest, mid)
		if i < 0 {
			return false
		}
		rest = rest[i+len(mid):]
	}
	return strings.HasSuffix(rest, last)
}

// Select returns the variables of environ that patterns select, sorted, as KEY=VALUE.
func Select(environ []string, patterns []string) []string {
	var out []string
	for _, kv := range environ {
		if name, _, ok := strings.Cut(kv, "="); ok && name != "" && Match(patterns, name) {
			out = append(out, kv)
		}
	}
	slices.Sort(out)
	return out
}

// Without returns the variables of kept that patterns do not select, in order.
func Without(kept []string, patterns []string) []string {
	if len(patterns) == 0 {
		return kept
	}
	var out []string
	for _, kv := range kept {
		if name, _, _ := strings.Cut(kv, "="); !Match(patterns, name) {
			out = append(out, kv)
		}
	}
	return out
}

// Strict returns the variables of environ a strict-mode step gets: StrictBase and what the declared and passed patterns select.
func Strict(environ []string, declared, passed []string) []string {
	var out []string
	for _, kv := range environ {
		name, _, ok := strings.Cut(kv, "=")
		if !ok || name == "" {
			continue
		}
		if slices.Contains(StrictBase, name) || Match(declared, name) || Match(passed, name) {
			out = append(out, kv)
		}
	}
	return out
}
