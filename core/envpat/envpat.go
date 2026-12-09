// Package envpat selects environment variables by name patterns: * wildcards and ! exclusions. Pure.
package envpat

import (
	"runtime"
	"slices"
	"strings"
)

// StrictBase are the variables a strict-mode step always gets, declared or not; on Windows also those a program needs
// to start, matched without case.
var StrictBase = strictBase(runtime.GOOS)

func strictBase(goos string) []string {
	if goos == "windows" {
		return []string{"PATH", "SHELL", "SYSTEMROOT", "COMSPEC", "PATHEXT", "WINDIR", "SYSTEMDRIVE"}
	}
	return []string{"PATH", "SHELL", "SYSTEMROOT"}
}

func baseName(base []string, name string, fold bool) bool {
	if !fold {
		return slices.Contains(base, name)
	}
	return slices.ContainsFunc(base, func(b string) bool { return strings.EqualFold(b, name) })
}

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

// Strict returns the variables of environ a strict-mode step gets: StrictBase and what the declared and passed patterns
// select, matched without case on Windows.
func Strict(environ []string, declared, passed []string) []string {
	return strict(environ, StrictBase, declared, passed, runtime.GOOS == "windows")
}

// Declared returns the variables of environ that the declared patterns select, in order, matched without case on
// Windows: the inherited variables a key hashes.
func Declared(environ []string, declared []string) []string {
	return strict(environ, nil, declared, nil, runtime.GOOS == "windows")
}

func strict(environ []string, base, declared, passed []string, fold bool) []string {
	if fold {
		declared, passed = upper(declared), upper(passed)
	}
	var out []string
	for _, kv := range environ {
		name, _, ok := strings.Cut(kv, "=")
		if !ok || name == "" {
			continue
		}
		key := name
		if fold {
			key = strings.ToUpper(name)
		}
		if baseName(base, name, fold) || Match(declared, key) || Match(passed, key) {
			out = append(out, kv)
		}
	}
	return out
}

func upper(patterns []string) []string {
	out := make([]string, len(patterns))
	for i, p := range patterns {
		out[i] = strings.ToUpper(p)
	}
	return out
}
