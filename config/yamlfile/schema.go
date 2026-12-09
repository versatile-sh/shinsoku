package yamlfile

import (
	"reflect"
	"strings"

	"github.com/versatile-sh/shinsoku/config/schemadoc"
)

var describe = map[string]string{
	"":                              "shinsoku.yml: the gates of a project and the steps each one runs.",
	"version":                       "The file format version; this build reads 1.",
	"ui":                            "What a run shows: stream prints start and end lines, tui is an interactive view. Default: tui on a terminal, stream elsewhere.",
	"gates":                         "The gates, by name. A command runs one gate: the only one, or the one named check, or the one --gate names.",
	"gates.*":                       "One gate: an ordered set of steps run together.",
	"gates.*.env":                   "Variables every step of the gate gets; a step's own env wins.",
	"gates.*.steps":                 "The steps of the gate, run in parallel where their needs and locks allow.",
	"gates.*.always":                "Globs of files that reach every step's cache key and every --affected selection.",
	"gates.*.cache":                 "Turns the result cache on for the gate; leave it out to run without a cache.",
	"gates.*.cache.agreements":      "Matching runs a step must show before its cached result is served instead of running it. At least 1.",
	"gates.*.cache.store":           "The cache store to use; leave it out for the local one.",
	"gates.*.cache.ignore-env":      "Names of inherited variables that never reach a cache key.",
	"gates.*.tools":                 "Commands whose output is part of every key, for example go version.",
	"gates.*.steps[]":               "One step: a command or a list of commands run through sh -c, stopping at the first failure.",
	"gates.*.steps[].id":            "The step's name; unique in the gate, without a #.",
	"gates.*.steps[].run":           "A command, or a list of commands run in order.",
	"gates.*.steps[].needs":         "Ids of steps that must pass first; a step whose need failed is skipped.",
	"gates.*.steps[].locks":         "Named resources: two steps that share a lock never run together.",
	"gates.*.steps[].env":           "Variables for this step, over the gate's env.",
	"gates.*.steps[].dir":           "The directory the step runs in, relative to this file.",
	"gates.*.steps[].timeout":       "How long the step may run before its process group is killed, for example 90s or 30m.",
	"gates.*.steps[].isolate":       "worktree runs the step in a fresh detached git worktree of HEAD.",
	"gates.*.steps[].inputs":        "Globs of the files the step reads, relative to the project; they key its cached result.",
	"gates.*.steps[].go":            "Marks the step as a Go task: its cache key follows the Go packages it covers.",
	"gates.*.steps[].go.packages":   "go list patterns the step covers; empty means ./...",
	"gates.*.steps[].go.flags":      "One string of build flags passed to go list, for example -tags or -mod.",
	"gates.*.steps[].outputs":       "Globs of the files the step writes, restored on a cache hit; an empty list says it writes none.",
	"gates.*.steps[].cache":         "false means this step is never cached.",
	"gates.*.steps[].persistent":    "The step never ends, such as a dev server.",
	"gates.*.steps[].interactive":   "The step reads the terminal.",
	"gates.*.steps[].interruptible": "A persistent step that a change may restart.",
	"gates.*.steps[].with":          "Persistent steps started together with this one.",
}

var enums = map[string][]any{
	"version":                 {Version},
	"ui":                      {"stream", "tui"},
	"gates.*.steps[].isolate": {"worktree"},
}

var required = map[string][]string{
	"":                {"version", "gates"},
	"gates.*":         {"steps"},
	"gates.*.cache":   {"agreements"},
	"gates.*.steps[]": {"id", "run"},
}

var minimums = map[string]int{"gates.*.cache.agreements": 1}

// Schema is the JSON Schema of shinsoku.yml, built from the types Parse decodes into so that both accept the same keys.
func Schema() []byte {
	return schemadoc.Marshal(schemadoc.Document("shinsoku.yml", node(reflect.TypeFor[file](), "")))
}

func node(t reflect.Type, path string) schemadoc.Schema {
	desc, ok := describe[path]
	if !ok {
		panic("yamlfile schema: no description for " + path)
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if values, ok := enums[path]; ok {
		return withEnum(t, desc, values)
	}
	switch t {
	case reflect.TypeFor[commands]():
		return schemadoc.Either(desc, schemadoc.Schema{"type": "string"}, schemadoc.Strings(desc))
	case reflect.TypeFor[duration]():
		return schemadoc.Str(desc)
	}
	switch t.Kind() {
	case reflect.Struct:
		props := map[string]schemadoc.Schema{}
		for i := range t.NumField() {
			f := t.Field(i)
			if key := keyOf(f); key != "" {
				props[key] = node(f.Type, join(path, key))
			}
		}
		return schemadoc.Object(desc, props, required[path]...)
	case reflect.Map:
		return schemadoc.Dict(desc, itemOf(t.Elem(), path+".*"))
	case reflect.Slice:
		return schemadoc.List(desc, itemOf(t.Elem(), path+"[]"))
	case reflect.Bool:
		return schemadoc.Bool(desc)
	case reflect.Int:
		return schemadoc.Int(desc, minimums[path])
	}
	return schemadoc.Str(desc)
}

func itemOf(t reflect.Type, path string) schemadoc.Schema {
	if t.Kind() != reflect.Struct {
		return schemadoc.Schema{"type": "string"}
	}
	return node(t, path)
}

func withEnum(t reflect.Type, desc string, values []any) schemadoc.Schema {
	if t.Kind() == reflect.Int {
		return schemadoc.Const(desc, values[0])
	}
	names := make([]string, len(values))
	for i, v := range values {
		names[i] = v.(string)
	}
	return schemadoc.Enum(desc, names...)
}

func keyOf(f reflect.StructField) string {
	key, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
	return key
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}
