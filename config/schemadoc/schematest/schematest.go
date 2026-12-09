// Package schematest checks a JSON value against the subset of JSON Schema the schemadoc documents use.
package schematest

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// Validate returns one line per way doc breaks schema; both are decoded JSON. With fragment set, the root's required keys may be absent.
func Validate(schema map[string]any, doc any, fragment bool) []string {
	var out []string
	check(schema, doc, "", fragment, &out)
	return out
}

func check(schema map[string]any, doc any, path string, fragment bool, out *[]string) {
	at := path
	if at == "" {
		at = "the document"
	}
	if alts, ok := schema["anyOf"].([]any); ok {
		for _, alt := range alts {
			var sub []string
			check(alt.(map[string]any), doc, path, fragment, &sub)
			if len(sub) == 0 {
				return
			}
		}
		*out = append(*out, at+": fits none of its alternatives")
		return
	}
	if want, ok := schema["enum"].([]any); ok && !slices.ContainsFunc(want, func(w any) bool { return fmt.Sprint(w) == fmt.Sprint(doc) }) {
		*out = append(*out, fmt.Sprintf("%s: %v is not one of %v", at, doc, want))
		return
	}
	if typ, ok := schema["type"].(string); ok && !isType(typ, doc) {
		*out = append(*out, fmt.Sprintf("%s: %T is not %s", at, doc, typ))
		return
	}
	if min, ok := schema["minimum"].(float64); ok {
		if n, isNum := doc.(float64); isNum && n < min {
			*out = append(*out, fmt.Sprintf("%s: %v is below %v", at, n, min))
		}
	}
	switch v := doc.(type) {
	case map[string]any:
		object(schema, v, path, fragment, out)
	case []any:
		if items, ok := schema["items"].(map[string]any); ok {
			for i, item := range v {
				check(items, item, fmt.Sprintf("%s[%d]", path, i), fragment, out)
			}
		}
	}
}

func object(schema map[string]any, doc map[string]any, path string, fragment bool, out *[]string) {
	props, _ := schema["properties"].(map[string]any)
	extra := schema["additionalProperties"]
	keys := make([]string, 0, len(doc))
	for k := range doc {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		sub := strings.TrimPrefix(path+"."+k, ".")
		if p, ok := props[k].(map[string]any); ok {
			check(p, doc[k], sub, false, out)
			continue
		}
		switch e := extra.(type) {
		case bool:
			if !e {
				*out = append(*out, "unknown key "+sub)
			}
		case map[string]any:
			check(e, doc[k], sub, false, out)
		}
	}
	if fragment {
		return
	}
	if req, ok := schema["required"].([]any); ok {
		for _, r := range req {
			if _, has := doc[r.(string)]; !has {
				*out = append(*out, strings.TrimPrefix(path+"."+r.(string), ".")+" is required")
			}
		}
	}
}

func isType(typ string, v any) bool {
	switch typ {
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "integer":
		n, ok := v.(float64)
		return ok && n == math.Trunc(n)
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	}
	return false
}

// Location is one object of a schema that names its keys: its path ("*" for any key of a dictionary, "[]" for an item) and the keys it takes.
type Location struct {
	Path []string
	Keys []string
}

// Locations returns every closed object of a decoded schema, parents before children.
func Locations(schema map[string]any) []Location {
	var out []Location
	walk(schema, nil, &out)
	return out
}

func walk(s map[string]any, path []string, out *[]Location) {
	if alts, ok := s["anyOf"].([]any); ok {
		for _, alt := range alts {
			walk(alt.(map[string]any), path, out)
		}
	}
	props, _ := s["properties"].(map[string]any)
	if s["additionalProperties"] == false && len(props) > 0 {
		keys := make([]string, 0, len(props))
		for k := range props {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		*out = append(*out, Location{Path: path, Keys: keys})
	}
	for _, k := range sortedKeys(props) {
		walk(props[k].(map[string]any), append(slices.Clone(path), k), out)
	}
	if extra, ok := s["additionalProperties"].(map[string]any); ok {
		walk(extra, append(slices.Clone(path), "*"), out)
	}
	if items, ok := s["items"].(map[string]any); ok {
		walk(items, append(slices.Clone(path), "[]"), out)
	}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Nest builds the smallest document that reaches path, with leaf as the object found there.
func Nest(path []string, leaf map[string]any) any {
	if len(path) == 0 {
		return leaf
	}
	rest := Nest(path[1:], leaf)
	switch path[0] {
	case "[]":
		return []any{rest}
	case "*":
		return map[string]any{"x": rest}
	}
	return map[string]any{path[0]: rest}
}

// Undescribed returns the paths of the properties of a decoded schema that carry no description.
func Undescribed(schema map[string]any) []string {
	var out []string
	for _, loc := range Locations(schema) {
		node := schema
		for _, p := range loc.Path {
			node = step(node, p)
		}
		props, _ := objectOf(node)["properties"].(map[string]any)
		for _, k := range loc.Keys {
			if d, _ := props[k].(map[string]any)["description"].(string); d == "" {
				out = append(out, strings.Join(append(slices.Clone(loc.Path), k), "."))
			}
		}
	}
	return out
}

func step(s map[string]any, p string) map[string]any {
	if alts, ok := s["anyOf"].([]any); ok {
		for _, alt := range alts {
			if got := step(alt.(map[string]any), p); got != nil {
				return got
			}
		}
		return nil
	}
	switch p {
	case "*":
		got, _ := s["additionalProperties"].(map[string]any)
		return got
	case "[]":
		got, _ := s["items"].(map[string]any)
		return got
	}
	props, _ := s["properties"].(map[string]any)
	got, _ := props[p].(map[string]any)
	return got
}

func objectOf(s map[string]any) map[string]any {
	if _, ok := s["properties"]; ok {
		return s
	}
	alts, _ := s["anyOf"].([]any)
	for _, alt := range alts {
		if got := objectOf(alt.(map[string]any)); got != nil {
			return got
		}
	}
	return nil
}

// Decode reads a published schema document.
func Decode(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("the schema is not JSON: %v", err)
	}
	return doc
}

// CheckLoader holds the loader to the schema: it must take every key the schema lists and refuse any other. build writes the
// smallest file that holds leaf at path; parse is the loader and returns its error text, empty when it takes the file.
func CheckLoader(t *testing.T, schema map[string]any, build func(path []string, leaf map[string]any) []byte, parse func([]byte) string) {
	t.Helper()
	const probe = "zzzprobe"
	for _, loc := range Locations(schema) {
		where := strings.Join(loc.Path, ".")
		for _, key := range loc.Keys {
			if msg := parse(build(loc.Path, map[string]any{key: 1})); strings.Contains(msg, fmt.Sprintf("unknown key %q", key)) {
				t.Errorf("the schema lists %q at %q, and the loader refuses it: %s", key, where, msg)
			}
		}
		if msg := parse(build(loc.Path, map[string]any{probe: 1})); !strings.Contains(msg, fmt.Sprintf("unknown key %q", probe)) {
			t.Errorf("the loader takes an unknown key at %q, and the schema forbids it: %q", where, msg)
		}
	}
}

// FromYAML reads a YAML document as the JSON value a schema is checked against.
func FromYAML(t *testing.T, data []byte) any {
	t.Helper()
	var v any
	if err := yaml.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
