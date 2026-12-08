package microfrontends

import (
	"fmt"
	"regexp"
	"strings"
)

type segKind int

const (
	literal segKind = iota
	one
	zeroOrMore
	oneOrMore
)

type segment struct {
	kind segKind
	text string
}

type route []segment

var paramName = regexp.MustCompile(`^:[A-Za-z_][A-Za-z0-9_]*[*+]?$`)

func compile(pattern string) (route, error) {
	if !strings.HasPrefix(pattern, "/") {
		return nil, fmt.Errorf("%q must start with /", pattern)
	}
	var r route
	segs := split(pattern)
	for i, s := range segs {
		if !strings.HasPrefix(s, ":") {
			if strings.ContainsAny(s, ":*?+(){}") {
				return nil, fmt.Errorf("%q: segment %q mixes text and a parameter; shinsoku reads /text, /:name, and a last /:name* or /:name+", pattern, s)
			}
			r = append(r, segment{kind: literal, text: s})
			continue
		}
		if !paramName.MatchString(s) {
			return nil, fmt.Errorf("%q: %q is not a parameter shinsoku reads: /:name, and a last /:name* or /:name+ (no optional parameters, no regular expressions)", pattern, s)
		}
		kind := one
		switch s[len(s)-1] {
		case '*':
			kind = zeroOrMore
		case '+':
			kind = oneOrMore
		}
		if (kind == zeroOrMore || kind == oneOrMore) && i != len(segs)-1 {
			return nil, fmt.Errorf("%q: %s must be the last segment", pattern, s)
		}
		r = append(r, segment{kind: kind})
	}
	return r, nil
}

func split(path string) []string {
	var out []string
	for s := range strings.SplitSeq(path, "/") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (r route) match(segs []string) bool {
	if len(r) == 0 {
		return len(segs) == 0
	}
	s := r[0]
	switch s.kind {
	case literal:
		return len(segs) > 0 && segs[0] == s.text && r[1:].match(segs[1:])
	case one:
		return len(segs) > 0 && r[1:].match(segs[1:])
	case zeroOrMore:
		return true
	default:
		return len(segs) > 0
	}
}
