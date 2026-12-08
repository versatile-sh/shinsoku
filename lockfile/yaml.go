package lockfile

import (
	"fmt"
	"strings"
	"unicode"
)

type yVal struct {
	kind  byte
	s     string
	pairs []yPair
}

type yPair struct {
	k string
	v yVal
}

func (v yVal) get(k string) (yVal, bool) {
	for _, p := range v.pairs {
		if p.k == k {
			return p.v, true
		}
	}
	return yVal{}, false
}

type yLine struct {
	indent int
	text   string
}

func parseYAML(data []byte) (yVal, error) {
	lines, err := yamlLines(string(data))
	if err != nil {
		return yVal{}, err
	}
	if len(lines) == 0 {
		return yVal{kind: 'm'}, nil
	}
	v, next, err := parseYAMLNode(lines, 0, lines[0].indent)
	if err != nil {
		return yVal{}, err
	}
	if next != len(lines) {
		return yVal{}, fmt.Errorf("lockfile yaml has trailing content at %q", lines[next].text)
	}
	return v, nil
}

func yamlLines(s string) ([]yLine, error) {
	var out []yLine
	for _, raw := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if strings.Contains(raw, "\t") {
			return nil, fmt.Errorf("lockfile yaml uses a tab (fix: regenerate the lockfile)")
		}
		text := stripYAMLComment(raw)
		if strings.TrimSpace(text) == "" {
			continue
		}
		out = append(out, yLine{indent: len(text) - len(strings.TrimLeft(text, " ")), text: strings.TrimSpace(text)})
	}
	return out, nil
}

func stripYAMLComment(s string) string {
	in := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if in != 0 {
			if c == in {
				in = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			in = c
			continue
		}
		if c == '#' && (i == 0 || s[i-1] == ' ') {
			return s[:i]
		}
	}
	return s
}

func parseYAMLNode(lines []yLine, i, indent int) (yVal, int, error) {
	if strings.HasPrefix(lines[i].text, "- ") {
		return parseYAMLSeq(lines, i, indent)
	}
	return parseYAMLMap(lines, i, indent)
}

func parseYAMLMap(lines []yLine, i, indent int) (yVal, int, error) {
	m := yVal{kind: 'm'}
	for i < len(lines) {
		ln := lines[i]
		if ln.indent < indent {
			break
		}
		if ln.indent > indent || strings.HasPrefix(ln.text, "- ") {
			return yVal{}, i, fmt.Errorf("lockfile yaml is indented out of place at %q", ln.text)
		}
		key, val, err := splitYAMLKey(ln.text)
		if err != nil {
			return yVal{}, i, err
		}
		i++
		child, next, err := yamlValue(lines, i, ln.indent, val)
		if err != nil {
			return yVal{}, i, err
		}
		m.pairs = append(m.pairs, yPair{k: key, v: child})
		i = next
	}
	return m, i, nil
}

func parseYAMLSeq(lines []yLine, i, indent int) (yVal, int, error) {
	s := yVal{kind: 'q'}
	for i < len(lines) {
		ln := lines[i]
		if ln.indent < indent {
			break
		}
		if ln.indent != indent || !strings.HasPrefix(ln.text, "- ") {
			return yVal{}, i, fmt.Errorf("lockfile yaml is indented out of place at %q", ln.text)
		}
		item := strings.TrimSpace(strings.TrimPrefix(ln.text, "- "))
		i++
		if item == "" {
			if i < len(lines) && lines[i].indent > ln.indent {
				child, next, err := parseYAMLNode(lines, i, lines[i].indent)
				if err != nil {
					return yVal{}, i, err
				}
				s.pairs = append(s.pairs, yPair{v: child})
				i = next
				continue
			}
			s.pairs = append(s.pairs, yPair{v: yVal{kind: 's'}})
			continue
		}
		key, val, keyErr := splitYAMLKey(item)
		if keyErr == nil && (val != "" || strings.HasSuffix(item, ":")) {
			child, next, err := yamlValue(lines, i, ln.indent, val)
			if err != nil {
				return yVal{}, i, err
			}
			s.pairs = append(s.pairs, yPair{v: yVal{kind: 'm', pairs: []yPair{{k: key, v: child}}}})
			i = next
			continue
		}
		child, err := yamlScalar(item)
		if err != nil {
			return yVal{}, i, err
		}
		s.pairs = append(s.pairs, yPair{v: child})
	}
	return s, i, nil
}

func yamlValue(lines []yLine, i, indent int, val string) (yVal, int, error) {
	if val == "" {
		if i < len(lines) && lines[i].indent > indent {
			return parseYAMLNode(lines, i, lines[i].indent)
		}
		return yVal{kind: 's'}, i, nil
	}
	if val == "|" || val == ">" || strings.HasPrefix(val, "|") || strings.HasPrefix(val, ">") {
		return yVal{}, i, fmt.Errorf("lockfile yaml uses a block scalar (fix: regenerate the lockfile)")
	}
	child, err := yamlScalar(val)
	return child, i, err
}

func yamlScalar(val string) (yVal, error) {
	if strings.HasPrefix(val, "{") {
		return parseFlowMap(val)
	}
	if strings.HasPrefix(val, "[") {
		return yVal{}, fmt.Errorf("lockfile yaml uses a flow sequence (fix: regenerate the lockfile)")
	}
	return yVal{kind: 's', s: unquoteScalar(val)}, nil
}

func splitYAMLKey(text string) (string, string, error) {
	if strings.HasPrefix(text, "\"") || strings.HasPrefix(text, "'") {
		q := text[0]
		end := 1
		for end < len(text) && text[end] != q {
			end++
		}
		if end >= len(text) {
			return "", "", fmt.Errorf("lockfile yaml has an unclosed key %q", text)
		}
		rest := strings.TrimSpace(text[end+1:])
		if !strings.HasPrefix(rest, ":") {
			return "", "", fmt.Errorf("lockfile yaml has no key at %q", text)
		}
		return unquoteScalar(text[:end+1]), strings.TrimSpace(rest[1:]), nil
	}
	if i := strings.Index(text, ": "); i >= 0 {
		return text[:i], strings.TrimSpace(text[i+2:]), nil
	}
	if strings.HasSuffix(text, ":") {
		return strings.TrimSpace(text[:len(text)-1]), "", nil
	}
	return "", "", fmt.Errorf("lockfile yaml has no key at %q", text)
}

func parseFlowMap(s string) (yVal, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return yVal{}, fmt.Errorf("lockfile yaml has a broken flow map %q", s)
	}
	body := strings.TrimSpace(s[1 : len(s)-1])
	m := yVal{kind: 'm'}
	if body == "" {
		return m, nil
	}
	for len(body) > 0 {
		body = strings.TrimLeftFunc(body, unicode.IsSpace)
		key, rest, err := flowKey(body)
		if err != nil {
			return yVal{}, err
		}
		rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
		val, next, err := flowValue(rest)
		if err != nil {
			return yVal{}, err
		}
		child, err := yamlScalar(val)
		if err != nil {
			return yVal{}, err
		}
		m.pairs = append(m.pairs, yPair{k: key, v: child})
		body = strings.TrimLeftFunc(next, unicode.IsSpace)
		if strings.HasPrefix(body, ",") {
			body = strings.TrimLeftFunc(body[1:], unicode.IsSpace)
		}
	}
	return m, nil
}

func flowKey(s string) (string, string, error) {
	if strings.HasPrefix(s, "\"") || strings.HasPrefix(s, "'") {
		q := s[0]
		end := 1
		for end < len(s) && s[end] != q {
			end++
		}
		if end >= len(s) {
			return "", "", fmt.Errorf("lockfile yaml has an unclosed flow key %q", s)
		}
		rest := strings.TrimLeftFunc(s[end+1:], unicode.IsSpace)
		if !strings.HasPrefix(rest, ":") {
			return "", "", fmt.Errorf("lockfile yaml has no flow key at %q", s)
		}
		return unquoteScalar(s[:end+1]), rest[1:], nil
	}
	i := strings.IndexByte(s, ':')
	if i < 0 {
		return "", "", fmt.Errorf("lockfile yaml has no flow key at %q", s)
	}
	return strings.TrimSpace(s[:i]), s[i+1:], nil
}

func flowValue(s string) (string, string, error) {
	if strings.HasPrefix(s, "{") {
		end, err := flowEnd(s, '{', '}')
		if err != nil {
			return "", "", err
		}
		return s[:end], s[end:], nil
	}
	in := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if in != 0 {
			if c == in {
				in = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			in = c
			continue
		}
		if c == ',' || c == '}' {
			return strings.TrimSpace(s[:i]), s[i:], nil
		}
	}
	return strings.TrimSpace(s), "", nil
}

func flowEnd(s string, open, close byte) (int, error) {
	depth := 0
	in := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if in != 0 {
			if c == in {
				in = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			in = c
			continue
		}
		if c == open {
			depth++
		}
		if c == close {
			depth--
			if depth == 0 {
				return i + 1, nil
			}
		}
	}
	return 0, fmt.Errorf("lockfile yaml has an unclosed flow map %q", s)
}

func unquoteScalar(s string) string {
	s = strings.TrimSpace(s)
	if len(s) < 2 {
		return s
	}
	q := s[0]
	if (q != '"' && q != '\'') || s[len(s)-1] != q {
		return s
	}
	body := s[1 : len(s)-1]
	if q == '\'' {
		return strings.ReplaceAll(body, "''", "'")
	}
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] == '\\' && i+1 < len(body) {
			i++
			switch body[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(body[i])
			}
			continue
		}
		b.WriteByte(body[i])
	}
	return b.String()
}
