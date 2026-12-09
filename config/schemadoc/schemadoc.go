// Package schemadoc builds the JSON Schema documents shinsoku publishes: the two configuration files and the JSON some commands print.
package schemadoc

import (
	"bytes"
	"encoding/json"
	"maps"
)

// Draft is the JSON Schema dialect every document declares.
const Draft = "https://json-schema.org/draft/2020-12/schema"

// Schema is one JSON Schema node.
type Schema map[string]any

func described(s Schema, desc string) Schema {
	if desc != "" {
		s["description"] = desc
	}
	return s
}

// Str is a string.
func Str(desc string) Schema { return described(Schema{"type": "string"}, desc) }

// Bool is a boolean.
func Bool(desc string) Schema { return described(Schema{"type": "boolean"}, desc) }

// Int is an integer of at least min.
func Int(desc string, min int) Schema {
	return described(Schema{"type": "integer", "minimum": min}, desc)
}

// Enum is a string that is one of values.
func Enum(desc string, values ...string) Schema {
	return Schema{"type": "string", "enum": values, "description": desc}
}

// Const is the one value an integer or string may take.
func Const(desc string, value any) Schema {
	return Schema{"enum": []any{value}, "description": desc}
}

// Any accepts every value; the loader checks it.
func Any(desc string) Schema { return Schema{"description": desc} }

// List is an array of items.
func List(desc string, items Schema) Schema {
	return described(Schema{"type": "array", "items": items}, desc)
}

// Strings is an array of strings.
func Strings(desc string) Schema { return List(desc, Schema{"type": "string"}) }

// Either accepts a value that fits any one of alternatives.
func Either(desc string, alternatives ...Schema) Schema {
	return described(Schema{"anyOf": alternatives}, desc)
}

// Object is an object that takes exactly the properties named, with required listed.
func Object(desc string, properties map[string]Schema, required ...string) Schema {
	s := Schema{"type": "object", "properties": properties, "additionalProperties": false, "description": desc}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

// Open is an object with the properties named that also takes keys the schema does not know.
func Open(desc string, properties map[string]Schema) Schema {
	return Schema{"type": "object", "properties": properties, "description": desc}
}

// Dict is an object whose every value fits values.
func Dict(desc string, values Schema) Schema {
	return Schema{"type": "object", "additionalProperties": values, "description": desc}
}

// Document makes root a published document with its dialect and title.
func Document(title string, root Schema) Schema {
	doc := Schema{"$schema": Draft, "title": title}
	maps.Copy(doc, root)
	return doc
}

// Marshal writes s as indented JSON with sorted keys and one trailing newline.
func Marshal(s Schema) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(s); err != nil {
		panic(err)
	}
	return buf.Bytes()
}
