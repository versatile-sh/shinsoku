package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// ComponentsVersion is the Version of the components this build writes; components of another version are not compared.
const ComponentsVersion = 1

// MaxListedBytes bounds the file names and digests one Components lists; the files beyond it are counted and covered by FilesDigest.
const MaxListedBytes = 256 << 10

const shortLen = 16

// Components is what one key was made of, kept after a step passed so that a later miss can name what changed: names and short
// digests, never a variable's value or a file's content.
type Components struct {
	Version     int               `json:"version"`
	Gate        string            `json:"gate"`
	Step        string            `json:"step"`
	Key         string            `json:"key"`
	Run         string            `json:"run"`
	Time        time.Time         `json:"time"`
	Definition  string            `json:"definition"`
	Command     string            `json:"command"`
	Flags       string            `json:"flags,omitempty"`
	Dir         string            `json:"dir,omitempty"`
	Isolate     string            `json:"isolate,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Inherited   map[string]string `json:"inherited,omitempty"`
	Inputs      map[string]string `json:"inputs,omitempty"`
	Always      map[string]string `json:"always,omitempty"`
	Unlisted    int               `json:"unlisted,omitempty"`
	FilesDigest string            `json:"files_digest"`
	Modules     []string          `json:"modules,omitempty"`
	Units       []string          `json:"units,omitempty"`
	Tools       map[string]string `json:"tools,omitempty"`
	Needs       map[string]string `json:"needs,omitempty"`
	External    string            `json:"external,omitempty"`
}

// Difference is one change between two Components: its class, the name that changed, how, and the line that says it.
type Difference struct {
	Class  string `json:"class"`
	Name   string `json:"name"`
	Change string `json:"change"`
	Line   string `json:"line"`
}

// The classes of a Difference.
const (
	ClassCommand    = "command"
	ClassFlags      = "flags"
	ClassDir        = "dir"
	ClassIsolate    = "isolate"
	ClassVariable   = "variable"
	ClassNeed       = "need"
	ClassTool       = "tool"
	ClassFile       = "file"
	ClassGlobal     = "global"
	ClassModule     = "module"
	ClassPackage    = "package"
	ClassExternal   = "external"
	ClassDefinition = "definition"
)

// The changes of a Difference.
const (
	Added   = "added"
	Removed = "removed"
	Changed = "changed"
)

func shortDigest(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])[:shortLen]
}

func shorten(d string) string {
	body, executable := strings.CutSuffix(d, "+x")
	if len(body) > shortLen {
		body = body[:shortLen]
	}
	if executable {
		return body + "+x"
	}
	return body
}

// Summarize keeps the names and short digests of in; flags is the Go packages and flags of the step, joined, which in alone does not name.
func Summarize(in Ingredients, flags string) Components {
	c := Components{
		Version: ComponentsVersion, Definition: shorten(in.Definition), Command: shortDigest(strings.Join(in.Command, "\x00")), Dir: in.Dir, Isolate: in.Isolate,
		Modules: sortedStrings(in.Modules), Units: sortedStrings(in.Units), External: shorten(in.External), FilesDigest: filesDigest(in),
	}
	if flags != "" {
		c.Flags = shortDigest(flags)
	}
	for name, value := range in.Env {
		if c.Env == nil {
			c.Env = map[string]string{}
		}
		c.Env[name] = shortDigest(value)
	}
	for _, kv := range in.Inherited {
		name, value, _ := strings.Cut(kv, "=")
		if c.Inherited == nil {
			c.Inherited = map[string]string{}
		}
		c.Inherited[name] = shortDigest(value)
	}
	for _, t := range in.Tools {
		if c.Tools == nil {
			c.Tools = map[string]string{}
		}
		c.Tools[t.Command] = shorten(t.Digest)
	}
	for _, n := range in.Needs {
		if c.Needs == nil {
			c.Needs = map[string]string{}
		}
		c.Needs[n.ID] = shorten(n.Key)
	}
	budget := MaxListedBytes
	c.Inputs, budget, c.Unlisted = list(sortedFiles(in.Inputs), budget, c.Unlisted)
	c.Always, _, c.Unlisted = list(sortedFiles(in.Always), budget, c.Unlisted)
	return c
}

func list(files []File, budget, unlisted int) (map[string]string, int, int) {
	var out map[string]string
	for i, f := range files {
		cost := len(f.Path) + shortLen + 8
		if cost > budget {
			return out, 0, unlisted + len(files) - i
		}
		budget -= cost
		if out == nil {
			out = map[string]string{}
		}
		out[f.Path] = shorten(f.Digest)
	}
	return out, budget, unlisted
}

func filesDigest(in Ingredients) string {
	h := sha256.New()
	for _, group := range [][]File{sortedFiles(in.Inputs), sortedFiles(in.Always)} {
		for _, f := range group {
			fmt.Fprintf(h, "%s\x00%s\x00", f.Path, f.Digest)
		}
		h.Write([]byte{1})
	}
	return hex.EncodeToString(h.Sum(nil))[:shortLen]
}

// Differences lists what changed from old to c in a fixed order, the definition last and only when nothing else explains it.
// A listing cut at MaxListedBytes says so when the unlisted files are all that differ.
func (c Components) Differences(old Components) []Difference {
	var out []Difference
	add := func(class, name, change, line string) {
		out = append(out, Difference{Class: class, Name: name, Change: change, Line: line})
	}
	if c.Command != old.Command {
		add(ClassCommand, "", Changed, "command changed")
	}
	if c.Flags != old.Flags {
		add(ClassFlags, "", Changed, "flags changed")
	}
	if c.Dir != old.Dir {
		add(ClassDir, "", Changed, "dir changed")
	}
	if c.Isolate != old.Isolate {
		add(ClassIsolate, "", Changed, "isolate changed")
	}
	out = append(out, compareMaps(ClassVariable, "variable %s %s", old.Env, c.Env)...)
	out = append(out, compareMaps(ClassVariable, "variable %s %s", old.Inherited, c.Inherited)...)
	out = append(out, compareMaps(ClassNeed, "need %s %s", old.Needs, c.Needs)...)
	for _, d := range compareMaps(ClassTool, "tool %s %s", old.Tools, c.Tools) {
		d.Line = fmt.Sprintf("tool %q %s", d.Name, d.Change)
		out = append(out, d)
	}
	out = append(out, compareSets(ClassModule, "go module %s %s", old.Modules, c.Modules)...)
	out = append(out, compareSets(ClassPackage, "package %s %s", old.Units, c.Units)...)
	if c.External != old.External {
		add(ClassExternal, "", Changed, "external dependencies changed")
	}
	out = append(out, compareMaps(ClassGlobal, "global file %s %s", old.Always, c.Always)...)
	files := compareMaps(ClassFile, "%s %s", old.Inputs, c.Inputs)
	for i := range files {
		if files[i].Change == Removed {
			files[i].Line = files[i].Name + " deleted"
		}
	}
	out = append(out, files...)
	switch {
	case c.FilesDigest != old.FilesDigest && !slices.ContainsFunc(out, func(d Difference) bool { return d.Class == ClassFile || d.Class == ClassGlobal }):
		add(ClassFile, "", Changed, unlistedLine(c, old))
	case c.Definition != old.Definition && !slices.ContainsFunc(out, func(d Difference) bool { return definitionClass(d) }):
		add(ClassDefinition, "", Changed, "definition changed: a setting of the step other than its command, dir, env, flags or needs")
	}
	return out
}

func unlistedLine(c, old Components) string {
	if c.Unlisted > 0 || old.Unlisted > 0 {
		return fmt.Sprintf("files changed beyond the %d files listed", len(c.Inputs)+len(c.Always))
	}
	return "files changed"
}

func definitionClass(d Difference) bool {
	switch d.Class {
	case ClassCommand, ClassFlags, ClassDir, ClassIsolate, ClassVariable:
		return true
	case ClassNeed:
		return d.Change != Changed
	}
	return false
}

func compareMaps(class, format string, old, now map[string]string) []Difference {
	var out []Difference
	names := map[string]bool{}
	for n := range old {
		names[n] = true
	}
	for n := range now {
		names[n] = true
	}
	for _, n := range slices.Sorted(maps.Keys(names)) {
		before, had := old[n]
		after, has := now[n]
		switch {
		case !had:
			out = append(out, Difference{Class: class, Name: n, Change: Added, Line: fmt.Sprintf(format, n, Added)})
		case !has:
			out = append(out, Difference{Class: class, Name: n, Change: Removed, Line: fmt.Sprintf(format, n, Removed)})
		case before != after:
			out = append(out, Difference{Class: class, Name: n, Change: Changed, Line: fmt.Sprintf(format, n, Changed)})
		}
	}
	return out
}

func compareSets(class, format string, old, now []string) []Difference {
	var out []Difference
	for _, n := range now {
		if !slices.Contains(old, n) {
			out = append(out, Difference{Class: class, Name: n, Change: Added, Line: fmt.Sprintf(format, n, Added)})
		}
	}
	for _, n := range old {
		if !slices.Contains(now, n) {
			out = append(out, Difference{Class: class, Name: n, Change: Removed, Line: fmt.Sprintf(format, n, Removed)})
		}
	}
	return out
}
