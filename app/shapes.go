package app

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/versatile-sh/shinsoku/config/jsonfile"
	"github.com/versatile-sh/shinsoku/config/yamlfile"
	"github.com/versatile-sh/shinsoku/schema"
)

const shapeListVersion = 1

type shape struct {
	name     string
	version  int
	summary  string
	document func() []byte
}

var shapes = []shape{
	{"shinsoku.yml", 1, "the configuration file shinsoku.yml, as a JSON Schema for editors", yamlfile.Schema},
	{"shinsoku.json", 1, "the configuration file shinsoku.json, as a JSON Schema for editors", jsonfile.Schema},
	{"config-check", configCheckVersion, "the JSON that config check --json prints", configCheckSchema},
	{"explain", explainVersion, "the JSON that explain --json prints", explainSchema},
	{"report", schema.Version, "report.json and report --json; no JSON Schema document is published", nil},
}

var schemaCommand = command{
	name: "schema", args: "[name]", summary: "List the versioned shapes shinsoku reads and prints, or print the JSON Schema of one.",
	about: "shinsoku schema lists each shape with its version; a version changes only when a field changes meaning or disappears.\n" +
		"shinsoku schema <name> prints the JSON Schema document of a shape, for example shinsoku schema shinsoku.yml > shinsoku.schema.json.",
	options: []option{{[]string{"json"}, "", "print the list as JSON: {\"schema\": 1, \"shapes\": [{name, version, summary, document}]}"}},
}

type shapeJSON struct {
	Name     string `json:"name"`
	Version  int    `json:"version"`
	Summary  string `json:"summary"`
	Document bool   `json:"document"`
}

func schemaCmd(args []string, stdout io.Writer) error {
	fs := flagSet(schemaCommand)
	asJSON := fs.Bool("json", false, "")
	positional, err := parseArgs(schemaCommand, fs, args)
	if err != nil {
		return err
	}
	switch len(positional) {
	case 0:
		return listShapes(stdout, *asJSON)
	case 1:
		return printShape(stdout, positional[0])
	}
	return badUsage("schema takes at most one name (see shinsoku schema --help)")
}

func listShapes(stdout io.Writer, asJSON bool) error {
	if asJSON {
		out := struct {
			Schema int         `json:"schema"`
			Shapes []shapeJSON `json:"shapes"`
		}{Schema: shapeListVersion, Shapes: make([]shapeJSON, len(shapes))}
		for i, s := range shapes {
			out.Shapes[i] = shapeJSON{s.name, s.version, s.summary, s.document != nil}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	for _, s := range shapes {
		fmt.Fprintf(w, "%s\tv%d\t%s\n", s.name, s.version, s.summary)
	}
	return w.Flush()
}

func printShape(stdout io.Writer, name string) error {
	i := slices.IndexFunc(shapes, func(s shape) bool { return s.name == name })
	if i < 0 {
		names := make([]string, len(shapes))
		for j, s := range shapes {
			names[j] = s.name
		}
		return badUsage(fmt.Sprintf("no shape %q (known: %s)", name, strings.Join(names, ", ")))
	}
	if shapes[i].document == nil {
		return badUsage(fmt.Sprintf("%s has a version and no JSON Schema document (see shinsoku schema)", name))
	}
	_, err := stdout.Write(shapes[i].document())
	return err
}
