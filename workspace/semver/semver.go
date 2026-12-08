// Package semver matches a package version against a dependency range, with the npm range rules.
package semver

import (
	"errors"
	"strconv"
	"strings"
)

// Version is a parsed major.minor.patch with its prerelease identifiers; build metadata is dropped.
type Version struct {
	Major, Minor, Patch int
	Pre                 []string
}

var errSyntax = errors.New("not a version range")

// Parse reads a full version such as 1.2.3, v1.2.3-beta.1 or 1.2.3+build.
func Parse(s string) (Version, error) {
	p, err := partial(strings.TrimSpace(s))
	if err != nil || p.parts < 3 {
		return Version{}, errSyntax
	}
	return p.v, nil
}

// Compare orders two versions: negative, zero or positive, by the precedence of semantic versioning.
func Compare(a, b Version) int {
	for _, d := range [3]int{a.Major - b.Major, a.Minor - b.Minor, a.Patch - b.Patch} {
		if d != 0 {
			return d
		}
	}
	switch {
	case len(a.Pre) == 0 && len(b.Pre) == 0:
		return 0
	case len(a.Pre) == 0:
		return 1
	case len(b.Pre) == 0:
		return -1
	}
	for i := 0; i < len(a.Pre) && i < len(b.Pre); i++ {
		if c := comparePre(a.Pre[i], b.Pre[i]); c != 0 {
			return c
		}
	}
	return len(a.Pre) - len(b.Pre)
}

func comparePre(a, b string) int {
	an, aerr := strconv.Atoi(a)
	bn, berr := strconv.Atoi(b)
	switch {
	case aerr == nil && berr == nil:
		return an - bn
	case aerr == nil:
		return -1
	case berr == nil:
		return 1
	}
	return strings.Compare(a, b)
}

type comparator struct {
	op string
	v  Version
}

func (c comparator) test(v Version) bool {
	d := Compare(v, c.v)
	switch c.op {
	case "<":
		return d < 0
	case "<=":
		return d <= 0
	case ">":
		return d > 0
	case ">=":
		return d >= 0
	}
	return d == 0
}

// Range is a parsed range: sets joined by ||, each set a list of comparators that all hold.
type Range struct {
	sets [][]comparator
}

// ParseRange reads an npm range such as ^1.2.0, ~1.2, 1.x, >=1 <2, 1.0.0 - 2 or a || of them; "" and * match any release.
func ParseRange(s string) (Range, error) {
	var r Range
	for _, part := range strings.Split(s, "||") {
		set, err := parseSet(strings.TrimSpace(part))
		if err != nil {
			return Range{}, err
		}
		r.sets = append(r.sets, set)
	}
	return r, nil
}

// Match reports whether v is in r; a prerelease matches only a set that names a prerelease of the same major.minor.patch.
func (r Range) Match(v Version) bool {
	for _, set := range r.sets {
		if matchSet(set, v) {
			return true
		}
	}
	return false
}

func matchSet(set []comparator, v Version) bool {
	for _, c := range set {
		if !c.test(v) {
			return false
		}
	}
	if len(v.Pre) == 0 {
		return true
	}
	for _, c := range set {
		if len(c.v.Pre) > 0 && c.v.Major == v.Major && c.v.Minor == v.Minor && c.v.Patch == v.Patch {
			return true
		}
	}
	return false
}

func parseSet(s string) ([]comparator, error) {
	fields := joinOps(strings.Fields(s))
	if len(fields) == 3 && fields[1] == "-" {
		return hyphen(fields[0], fields[2])
	}
	if len(fields) == 0 {
		return []comparator{{op: ">=", v: Version{}}}, nil
	}
	var out []comparator
	for _, f := range fields {
		cs, err := expand(f)
		if err != nil {
			return nil, err
		}
		out = append(out, cs...)
	}
	return out, nil
}

func joinOps(fields []string) []string {
	var out []string
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if isOp(f) && i+1 < len(fields) {
			f += fields[i+1]
			i++
		}
		out = append(out, f)
	}
	return out
}

func isOp(s string) bool {
	switch s {
	case "<", "<=", ">", ">=", "=", "^", "~", "~>":
		return true
	}
	return false
}

func splitOp(s string) (string, string) {
	for _, op := range []string{"<=", ">=", "~>", "<", ">", "=", "^", "~"} {
		if strings.HasPrefix(s, op) {
			return op, strings.TrimSpace(s[len(op):])
		}
	}
	return "", s
}

type partialVersion struct {
	v     Version
	parts int
}

func partial(s string) (partialVersion, error) {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "=")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	var p partialVersion
	core, pre, hasPre := strings.Cut(s, "-")
	if hasPre {
		if pre == "" {
			return p, errSyntax
		}
		p.v.Pre = strings.Split(pre, ".")
	}
	if core == "" || core == "*" || core == "x" || core == "X" {
		if hasPre {
			return p, errSyntax
		}
		return p, nil
	}
	nums := strings.Split(core, ".")
	if len(nums) > 3 {
		return p, errSyntax
	}
	for i, n := range nums {
		if n == "x" || n == "X" || n == "*" {
			break
		}
		val, err := strconv.Atoi(n)
		if err != nil || val < 0 || n[0] == '+' {
			return p, errSyntax
		}
		switch i {
		case 0:
			p.v.Major = val
		case 1:
			p.v.Minor = val
		default:
			p.v.Patch = val
		}
		p.parts = i + 1
	}
	if hasPre && p.parts < 3 {
		return p, errSyntax
	}
	return p, nil
}

func upper(p partialVersion) Version {
	switch p.parts {
	case 0:
		return Version{Major: 1 << 30}
	case 1:
		return Version{Major: p.v.Major + 1, Pre: []string{"0"}}
	default:
		return Version{Major: p.v.Major, Minor: p.v.Minor + 1, Pre: []string{"0"}}
	}
}

func expand(f string) ([]comparator, error) {
	op, rest := splitOp(f)
	p, err := partial(rest)
	if err != nil {
		return nil, err
	}
	lo := p.v
	switch op {
	case "^":
		return caret(p), nil
	case "~", "~>":
		if p.parts <= 1 {
			return []comparator{{">=", lo}, {"<", upper(partialVersion{v: lo, parts: min(p.parts, 1)})}}, nil
		}
		return []comparator{{">=", lo}, {"<", upper(partialVersion{v: lo, parts: 2})}}, nil
	case "", "=":
		if p.parts == 3 {
			return []comparator{{"=", lo}}, nil
		}
		if p.parts == 0 {
			return []comparator{{">=", Version{}}}, nil
		}
		return []comparator{{">=", lo}, {"<", upper(p)}}, nil
	case ">":
		if p.parts == 0 {
			return []comparator{{"<", Version{}}}, nil
		}
		if p.parts < 3 {
			next := upper(p)
			next.Pre = nil
			return []comparator{{">=", next}}, nil
		}
	case "<=":
		if p.parts == 0 {
			return []comparator{{">=", Version{}}}, nil
		}
		if p.parts < 3 {
			return []comparator{{"<", upper(p)}}, nil
		}
	case ">=", "<":
		if p.parts == 0 {
			if op == "<" {
				return []comparator{{"<", Version{}}}, nil
			}
			return []comparator{{">=", Version{}}}, nil
		}
	}
	return []comparator{{op, lo}}, nil
}

func caret(p partialVersion) []comparator {
	lo := p.v
	if p.parts == 0 {
		return []comparator{{">=", Version{}}}
	}
	var hi Version
	switch {
	case lo.Major > 0 || p.parts == 1:
		hi = Version{Major: lo.Major + 1, Pre: []string{"0"}}
	case lo.Minor > 0 || p.parts == 2:
		hi = Version{Minor: lo.Minor + 1, Pre: []string{"0"}}
	default:
		hi = Version{Patch: lo.Patch + 1, Pre: []string{"0"}}
	}
	return []comparator{{">=", lo}, {"<", hi}}
}

func hyphen(from, to string) ([]comparator, error) {
	lo, err := partial(from)
	if err != nil {
		return nil, err
	}
	hi, err := partial(to)
	if err != nil {
		return nil, err
	}
	out := []comparator{{">=", lo.v}}
	switch hi.parts {
	case 0:
	case 3:
		out = append(out, comparator{"<=", hi.v})
	default:
		out = append(out, comparator{"<", upper(hi)})
	}
	return out, nil
}
