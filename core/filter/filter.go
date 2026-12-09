// Package filter selects workspace packages with --filter selectors: a name or glob, a directory, a git range, the
// packages that depend on them or that they depend on, and exclusions. Pure: the changed files come from a callback.
package filter

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/core/affect"
	"github.com/versatile-sh/shinsoku/port"
)

// Range is a git range: the packages changed from From to To, or from From to the working tree when To is empty.
type Range struct {
	From string
	To   string
}

// Selector is one parsed --filter value. Tag selects tasks by task or package tag and Task one <package>#<task>;
// both reach other tasks through the task graph instead of the package graph.
type Selector struct {
	Raw          string
	Exclude      bool
	Name         string
	Tag          string
	Task         string
	Dir          string
	Range        *Range
	Dependencies bool
	Dependents   bool
	ExcludeSelf  bool
}

// SyntaxError is a selector that cannot be parsed; its message names the fix.
type SyntaxError string

// Error returns the message, which names the fix.
func (e SyntaxError) Error() string { return string(e) }

func syntax(raw, problem, fix string) error {
	return SyntaxError(fmt.Sprintf("--filter %q: %s (fix: %s)", raw, problem, fix))
}

// Parse reads one selector: [!][...][^]name[{dir}][[range]][^][...], where name, dir or range may stand alone;
// name may be tag:<label>, tag:"<literal>" or <package>#<task>.
func Parse(raw string) (Selector, error) {
	s := Selector{Raw: raw}
	body := strings.TrimSpace(raw)
	if rest, ok := strings.CutPrefix(body, "!"); ok {
		s.Exclude, body = true, rest
	}
	if rest, ok := strings.CutPrefix(body, "..."); ok {
		s.Dependents, body = true, rest
		if rest, ok = strings.CutPrefix(body, "^"); ok {
			s.ExcludeSelf, body = true, rest
		}
	}
	quoted := false
	if rest, ok := strings.CutPrefix(body, `tag:"`); ok {
		end := strings.Index(rest, `"`)
		if end < 0 {
			return Selector{}, syntax(raw, "the quoted tag has no closing quote", `write tag:"label"`)
		}
		s.Tag, body, quoted = rest[:end], rest[end+1:], true
		if s.Tag == "" {
			return Selector{}, syntax(raw, "the tag is empty", "write tag:<label>")
		}
	}
	if rest, ok := strings.CutSuffix(body, "..."); ok {
		s.Dependencies, body = true, rest
		if rest, ok = strings.CutSuffix(body, "^"); ok {
			if s.ExcludeSelf {
				return Selector{}, syntax(raw, "^ appears twice", "write it once, before the name after ... or before the trailing ...")
			}
			s.ExcludeSelf, body = true, rest
		}
	}
	if strings.HasSuffix(body, "]") {
		open := strings.LastIndex(body, "[")
		if open < 0 {
			return Selector{}, syntax(raw, "a ] has no [", "write the range as [from] or [from...to]")
		}
		r, err := parseRange(raw, body[open+1:len(body)-1])
		if err != nil {
			return Selector{}, err
		}
		s.Range, body = &r, body[:open]
	}
	if strings.HasSuffix(body, "}") {
		open := strings.LastIndex(body, "{")
		if open < 0 {
			return Selector{}, syntax(raw, "a } has no {", "write the directory as {./dir}")
		}
		s.Dir, body = strings.TrimPrefix(body[open+1:len(body)-1], "./"), body[:open]
		if s.Dir == "" {
			return Selector{}, syntax(raw, "the directory in {} is empty", "write {./apps/web}")
		}
	}
	if strings.HasPrefix(body, "./") || strings.HasPrefix(body, "../") {
		if s.Dir != "" {
			return Selector{}, syntax(raw, "two directories", "keep one of them")
		}
		s.Dir, body = strings.TrimPrefix(body, "./"), ""
	}
	if strings.HasPrefix(body, "^") {
		return Selector{}, syntax(raw, "^ needs ... on one side", "write ...^name or name^...")
	}
	s.Name = body
	if quoted && s.Name != "" {
		return Selector{}, syntax(raw, fmt.Sprintf("%q follows the quoted tag", s.Name), "put ... at the ends, {dir} and [range] after the tag")
	}
	if tag, ok := strings.CutPrefix(s.Name, "tag:"); ok {
		if tag == "" {
			return Selector{}, syntax(raw, "the tag is empty", "write tag:<label>")
		}
		if strings.ContainsAny(tag, `{}[]^"`) || strings.Contains(tag, "...") {
			return Selector{}, syntax(raw, fmt.Sprintf("%q is not a plain tag", tag), `quote a tag that holds {, }, [, ], ^ or ...: tag:"<literal>"`)
		}
		s.Tag, s.Name = tag, ""
	}
	if strings.Contains(s.Name, "#") {
		if s.Dir != "" || s.Range != nil {
			return Selector{}, syntax(raw, "a task identifier takes no {dir} or [range]", "write <package>#<task>, or a package name with {dir} or [range]")
		}
		s.Task, s.Name = s.Name, ""
	}
	if s.TaskLevel() {
		return checked(raw, s)
	}
	if s.Name == "" && s.Dir == "" && s.Range == nil {
		return Selector{}, syntax(raw, "it selects nothing", "name a package, a {./dir} or a [git range]")
	}
	if strings.ContainsAny(s.Name, "{}[]^") || strings.Contains(s.Name, "...") {
		return Selector{}, syntax(raw, fmt.Sprintf("%q is not a package name", s.Name), "put ... at the ends, {dir} and [range] after the name")
	}
	return checked(raw, s)
}

func checked(raw string, s Selector) (Selector, error) {
	if s.ExcludeSelf && !s.Dependents && !s.Dependencies {
		return Selector{}, syntax(raw, "^ needs ... on one side", "write ...^name or name^...")
	}
	return s, nil
}

// TaskLevel reports whether s selects tasks rather than packages.
func (s Selector) TaskLevel() bool { return s.Tag != "" || s.Task != "" }

func parseRange(raw, text string) (Range, error) {
	from, to, two := strings.Cut(text, "...")
	if from == "" || (two && to == "") {
		return Range{}, syntax(raw, "the git range is empty on one side", "write [ref] or [from...to]")
	}
	return Range{From: from, To: to}, nil
}

// Changes returns the files changed in a range, as paths relative to the project root.
type Changes func(Range) ([]string, error)

// Locked returns the packages the changed files of a range reach through the lockfile, each with its reason; nil when none.
type Locked func(r Range, files []string) (map[string]string, error)

// Select returns the sorted names the selectors choose: the union of those without !, or every package when none,
// minus those with !. notes say what was assumed, such as every package changed in a shallow clone.
func Select(w port.Workspace, always []string, sels []Selector, changes Changes, locked Locked) (names, notes []string, err error) {
	x := resolver{w: w, always: always, changes: changes, locked: locked, byName: map[string]port.Package{}, up: map[string][]string{}, ranges: map[Range][]string{}}
	for _, p := range w.Packages {
		x.byName[p.Name] = p
		for _, d := range p.Deps {
			x.up[d] = append(x.up[d], p.Name)
		}
	}
	chosen, dropped, includes := map[string]bool{}, map[string]bool{}, false
	for _, s := range sels {
		set, err := x.selector(s)
		if err != nil {
			return nil, nil, err
		}
		target := chosen
		if s.Exclude {
			target = dropped
		} else {
			includes = true
		}
		for _, n := range set {
			target[n] = true
		}
	}
	var out []string
	for _, p := range w.Packages {
		if (chosen[p.Name] || !includes) && !dropped[p.Name] {
			out = append(out, p.Name)
		}
	}
	slices.Sort(out)
	return out, x.notes, nil
}

type resolver struct {
	notes   []string
	w       port.Workspace
	always  []string
	changes Changes
	locked  Locked
	byName  map[string]port.Package
	up      map[string][]string
	ranges  map[Range][]string
}

func (x *resolver) selector(s Selector) ([]string, error) {
	entries, err := x.entries(s)
	if err != nil {
		return nil, err
	}
	reached := map[string]bool{}
	for _, e := range entries {
		reached[e] = true
		if s.Dependents {
			x.walk(e, reached, func(n string) []string { return x.up[n] })
		}
	}
	if s.Dependencies {
		for _, e := range slices.Collect(maps.Keys(reached)) {
			x.walk(e, reached, func(n string) []string { return x.byName[n].Deps })
		}
	}
	if s.ExcludeSelf {
		for _, e := range entries {
			delete(reached, e)
		}
	}
	return slices.Collect(maps.Keys(reached)), nil
}

func (x *resolver) walk(from string, seen map[string]bool, next func(string) []string) {
	visited := map[string]bool{from: true}
	var visit func(n string)
	visit = func(n string) {
		for _, d := range next(n) {
			if !visited[d] {
				visited[d] = true
				seen[d] = true
				visit(d)
			}
		}
	}
	visit(from)
}

func (x *resolver) entries(s Selector) ([]string, error) {
	var changed map[string]bool
	if s.Range != nil {
		names, err := x.changedIn(*s.Range)
		if err != nil {
			return nil, err
		}
		changed = map[string]bool{}
		for _, n := range names {
			changed[n] = true
		}
	}
	var dir affect.Patterns
	if s.Dir != "" {
		var err error
		if dir, err = affect.Compile([]string{s.Dir}); err != nil {
			return nil, syntax(s.Raw, err.Error(), "write a directory glob such as {./packages/*}")
		}
	}
	if s.Name != "" && !strings.Contains(s.Name, "*") {
		if _, ok := x.byName[s.Name]; !ok {
			return nil, syntax(s.Raw, fmt.Sprintf("no package is named %q", s.Name), "use one of "+strings.Join(x.names(), ", "))
		}
	}
	var out []string
	for _, p := range x.w.Packages {
		if s.Name != "" && !wildcard(s.Name, p.Name) {
			continue
		}
		if s.Dir != "" {
			if ok, _ := dir.Match(p.Dir); !ok {
				continue
			}
		}
		if changed != nil && !changed[p.Name] {
			continue
		}
		out = append(out, p.Name)
	}
	return out, nil
}

func (x *resolver) names() []string {
	out := make([]string, len(x.w.Packages))
	for i, p := range x.w.Packages {
		out[i] = p.Name
	}
	return out
}

func (x *resolver) changedIn(r Range) ([]string, error) {
	if names, ok := x.ranges[r]; ok {
		return names, nil
	}
	files, err := x.changes(r)
	if errors.Is(err, port.ErrShallow) {
		x.notes = append(x.notes, err.Error()+": every package counts as changed (fix: fetch the full history)")
		x.ranges[r] = x.names()
		return x.ranges[r], nil
	}
	if err != nil {
		return nil, err
	}
	names, err := Owners(x.w, x.always, files)
	if err != nil {
		return nil, err
	}
	if x.locked != nil {
		reached, err := x.locked(r, files)
		if err != nil {
			return nil, err
		}
		for n := range reached {
			if !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
		slices.Sort(names)
	}
	x.ranges[r] = names
	return names, nil
}

// Owners returns the packages a set of changed files reaches: the package whose directory holds the file, and every
// package when a file matches always. Files outside every package reach none.
func Owners(w port.Workspace, always []string, files []string) ([]string, error) {
	global, err := affect.Compile(always)
	if err != nil {
		return nil, err
	}
	hit := map[string]bool{}
	for _, f := range files {
		if ok, _ := global.Match(f); ok {
			out := make([]string, len(w.Packages))
			for i, p := range w.Packages {
				out[i] = p.Name
			}
			return out, nil
		}
		if p, ok := owner(w, f); ok {
			hit[p] = true
		}
	}
	out := make([]string, 0, len(hit))
	for n := range hit {
		out = append(out, n)
	}
	slices.Sort(out)
	return out, nil
}

func owner(w port.Workspace, file string) (string, bool) {
	best, name := -1, ""
	for _, p := range w.Packages {
		dir := strings.Trim(p.Dir, "/")
		if (dir == "" || file == dir || strings.HasPrefix(file, dir+"/")) && len(dir) > best {
			best, name = len(dir), p.Name
		}
	}
	return name, best >= 0
}

func wildcard(pattern, name string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == name
	}
	rest, ok := strings.CutPrefix(name, parts[0])
	if !ok {
		return false
	}
	for _, mid := range parts[1 : len(parts)-1] {
		i := strings.Index(rest, mid)
		if i < 0 {
			return false
		}
		rest = rest[i+len(mid):]
	}
	return strings.HasSuffix(rest, parts[len(parts)-1])
}

// Why says, for each package of names, what makes it affected: a global file, its own files, its locked reason, or the
// changed packages it depends on.
func Why(w port.Workspace, always, files []string, locked map[string]string, names []string) (map[string]string, error) {
	all, err := reasons(w, always, files, locked, names, false)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(all))
	for n, rs := range all {
		out[n] = Summary(rs)
	}
	return out, nil
}

// Summary is the one line a run prints for a package's reasons: the first global file, else its own files, else its
// lockfile reason, else the changed packages it depends on.
func Summary(rs []Reason) string {
	byKind := map[string][]string{}
	for _, r := range rs {
		switch r.Kind {
		case ReasonGlobal:
			return "global dependency " + r.File + " changed"
		case ReasonShallow:
			return r.Detail
		case ReasonFile:
			byKind[r.Kind] = append(byKind[r.Kind], r.File)
		case ReasonLockfile:
			byKind[r.Kind] = append(byKind[r.Kind], r.Detail)
		case ReasonDependency:
			byKind[r.Kind] = append(byKind[r.Kind], r.Package)
		}
	}
	switch {
	case len(byKind[ReasonFile]) > 0:
		return "changed: " + listed(byKind[ReasonFile])
	case len(byKind[ReasonLockfile]) > 0:
		return byKind[ReasonLockfile][0]
	}
	return "depends on changed " + listed(byKind[ReasonDependency])
}

func listed(items []string) string {
	if len(items) <= 3 {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s (+%d more)", strings.Join(items[:3], ", "), len(items)-3)
}
