package generate

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
)

// Filters change the case of a value: {{ name | kebab }} turns "Date Picker" into "date-picker".
var Filters = map[string]func(string) string{
	"lower":  strings.ToLower,
	"upper":  strings.ToUpper,
	"kebab":  func(s string) string { return strings.Join(words(s), "-") },
	"snake":  func(s string) string { return strings.Join(words(s), "_") },
	"camel":  func(s string) string { return camel(words(s), false) },
	"pascal": func(s string) string { return camel(words(s), true) },
}

// Expand replaces every {{ name }} and {{ name | filter | ... }} in text with the value of the prompt name; an
// unknown name or filter, or a {{ without its }}, is an error that names it. Nothing else in text is read.
func Expand(text string, values map[string]string) (string, error) {
	var b strings.Builder
	var unknown []string
	for {
		start := strings.Index(text, "{{")
		if start < 0 {
			b.WriteString(text)
			break
		}
		end := strings.Index(text[start+2:], "}}")
		if end < 0 {
			return "", fmt.Errorf("%q opens {{ and never closes it with }}", clip(text[start:]))
		}
		b.WriteString(text[:start])
		v, err := placeholder(text[start+2:start+2+end], values)
		if err != nil {
			unknown = append(unknown, err.Error())
		}
		b.WriteString(v)
		text = text[start+2+end+2:]
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		return "", fmt.Errorf("%s (values: %s; filters: %s)", strings.Join(slices.Compact(unknown), ", "), list(slices.Sorted(maps.Keys(values))), strings.Join(slices.Sorted(maps.Keys(Filters)), ", "))
	}
	return b.String(), nil
}

func placeholder(inner string, values map[string]string) (string, error) {
	parts := strings.Split(inner, "|")
	name := strings.TrimSpace(parts[0])
	v, ok := values[name]
	if !ok {
		return "", fmt.Errorf("unknown placeholder {{ %s }}", strings.TrimSpace(inner))
	}
	for _, f := range parts[1:] {
		fn, ok := Filters[strings.TrimSpace(f)]
		if !ok {
			return "", fmt.Errorf("unknown filter %q in {{ %s }}", strings.TrimSpace(f), strings.TrimSpace(inner))
		}
		v = fn(v)
	}
	return v, nil
}

func list(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

func clip(s string) string {
	if len(s) > 40 {
		return s[:40] + "..."
	}
	return s
}

func words(s string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	runes := []rune(s)
	for i, r := range runes {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			flush()
			continue
		case unicode.IsUpper(r) && len(cur) > 0 && (unicode.IsLower(cur[len(cur)-1]) || i+1 < len(runes) && unicode.IsLower(runes[i+1])):
			flush()
		}
		cur = append(cur, r)
	}
	flush()
	return out
}

func camel(ws []string, upperFirst bool) string {
	var b strings.Builder
	for i, w := range ws {
		if i == 0 && !upperFirst {
			b.WriteString(w)
			continue
		}
		r := []rune(w)
		b.WriteString(strings.ToUpper(string(r[0])) + string(r[1:]))
	}
	return b.String()
}
