// Package cache decides what the result cache does for each step: its key, whether a hit may be used, what a check
// against a real run proves, and the streaks of the cache ledger. Pure.
package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

// File is one file a key covers: its path and the digest of its content.
type File struct {
	Path   string `json:"path"`
	Digest string `json:"digest"`
}

// Tool is one fingerprint command and the digest of what it printed.
type Tool struct {
	Command string `json:"command"`
	Digest  string `json:"digest"`
}

// Need is the key of one step a step needs.
type Need struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

// Ingredients is everything that can change a step's result; two equal Ingredients give the same key.
type Ingredients struct {
	Definition string            `json:"definition"`
	Command    []string          `json:"command"`
	Dir        string            `json:"dir"`
	Env        map[string]string `json:"env"`
	Inherited  []string          `json:"inherited"`
	Isolate    string            `json:"isolate"`
	Inputs     []File            `json:"inputs"`
	Always     []File            `json:"always"`
	Modules    []string          `json:"modules"`
	Tools      []Tool            `json:"tools"`
	Needs      []Need            `json:"needs"`
	Units      []string          `json:"units"`
	External   string            `json:"external,omitempty"`
}

// Key is the hex SHA-256 of the canonical form of in: every list sorted, every map by key; empty when it cannot be encoded.
func Key(in Ingredients) string {
	h := sha256.New()
	enc := json.NewEncoder(&untrailed{w: h})
	if err := enc.Encode(canonical(in)); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func canonical(in Ingredients) Ingredients {
	c := in
	c.Command = slices.Clone(in.Command)
	c.Inherited = sortedStrings(in.Inherited)
	c.Modules = sortedStrings(in.Modules)
	c.Units = sortedStrings(in.Units)
	c.Inputs = sortedFiles(in.Inputs)
	c.Always = sortedFiles(in.Always)
	c.Tools = slices.SortedFunc(slices.Values(in.Tools), func(a, b Tool) int { return strings.Compare(a.Command, b.Command) })
	c.Needs = slices.SortedFunc(slices.Values(in.Needs), func(a, b Need) int { return strings.Compare(a.ID, b.ID) })
	return c
}

type untrailed struct {
	w       io.Writer
	pending bool
}

func (u *untrailed) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if u.pending {
		if _, err := u.w.Write([]byte{'\n'}); err != nil {
			return 0, err
		}
	}
	body, last := p[:len(p)-1], p[len(p)-1]
	if _, err := u.w.Write(body); err != nil {
		return 0, err
	}
	if last == '\n' {
		u.pending = true
		return len(p), nil
	}
	u.pending = false
	_, err := u.w.Write([]byte{last})
	return len(p), err
}

func sortedStrings(list []string) []string {
	if len(list) == 0 {
		return nil
	}
	if slices.IsSorted(list) {
		return list
	}
	return slices.Sorted(slices.Values(list))
}

// Digest is the hex SHA-256 of data.
func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func sortedFiles(files []File) []File {
	if len(files) == 0 {
		return nil
	}
	if slices.IsSortedFunc(files, func(a, b File) int { return strings.Compare(a.Path, b.Path) }) {
		return files
	}
	return slices.SortedFunc(slices.Values(files), func(a, b File) int { return strings.Compare(a.Path, b.Path) })
}

// Describe names what went into a key, never a variable's value: counts, names and short digests, one line each.
func Describe(in Ingredients) []string {
	short := func(d string) string {
		if len(d) > 12 {
			return d[:12]
		}
		return d
	}
	files := func(fs []File) string {
		const shown = 10
		var parts []string
		for _, f := range sortedFiles(fs) {
			parts = append(parts, f.Path+"@"+short(f.Digest))
		}
		if len(parts) > shown {
			return fmt.Sprintf("%s and %d more", strings.Join(parts[:shown], " "), len(parts)-shown)
		}
		return strings.Join(parts, " ")
	}
	out := []string{
		"command: " + strings.Join(in.Command, "; "),
		fmt.Sprintf("dir %q, isolate %q, definition %s", in.Dir, in.Isolate, short(in.Definition)),
		fmt.Sprintf("env: %s", strings.Join(slices.Sorted(maps.Keys(in.Env)), ", ")),
		fmt.Sprintf("inherited env: %d variables", len(in.Inherited)),
		fmt.Sprintf("inputs: %d files %s", len(in.Inputs), files(in.Inputs)),
		fmt.Sprintf("always: %d files %s", len(in.Always), files(in.Always)),
	}
	if len(in.Modules) > 0 {
		out = append(out, "modules: "+strings.Join(slices.Sorted(slices.Values(in.Modules)), " "))
	}
	for _, t := range in.Tools {
		out = append(out, fmt.Sprintf("tool %q: %s", t.Command, short(t.Digest)))
	}
	for _, n := range in.Needs {
		out = append(out, fmt.Sprintf("needs %s: %s", n.ID, short(n.Key)))
	}
	if len(in.Units) > 0 {
		out = append(out, "units: "+strings.Join(in.Units, " "))
	}
	if in.External != "" {
		out = append(out, "external dependencies: "+short(in.External))
	}
	return out
}
