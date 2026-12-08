// Package graph renders a task graph as Graphviz DOT, Mermaid, JSON, SVG or HTML; an edge points from a task to what it needs and
// from a package to what it imports.
package graph

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/versatile-sh/shinsoku/core/graph"
	"github.com/versatile-sh/shinsoku/port"
)

// The formats a graph renders to.
const (
	FormatDOT     = "dot"
	FormatMermaid = "mermaid"
	FormatJSON    = "json"
	FormatSVG     = "svg"
	FormatHTML    = "html"
)

// FormatOf picks the format from a file name: .dot or .gv, .mmd or .mermaid, .json, .svg, .html or .htm; an empty name is DOT.
func FormatOf(name string) (string, error) {
	switch strings.ToLower(filepath.Ext(name)) {
	case "":
		if name == "" {
			return FormatDOT, nil
		}
	case ".dot", ".gv":
		return FormatDOT, nil
	case ".mmd", ".mermaid":
		return FormatMermaid, nil
	case ".json":
		return FormatJSON, nil
	case ".svg":
		return FormatSVG, nil
	case ".html", ".htm":
		return FormatHTML, nil
	}
	return "", fmt.Errorf("graph file %q has no known extension (fix: end it in .dot, .mmd, .json, .svg or .html): %w", name, port.ErrInvalid)
}

// Write renders g in format to w.
func Write(w io.Writer, g graph.Graph, format string) error {
	switch format {
	case FormatDOT:
		return DOT(w, g)
	case FormatMermaid:
		return Mermaid(w, g)
	case FormatJSON:
		return JSON(w, g)
	case FormatSVG:
		return SVG(w, g)
	case FormatHTML:
		return HTML(w, g)
	}
	return fmt.Errorf("unknown graph format %q (fix: use dot, mermaid, json, svg or html): %w", format, port.ErrInvalid)
}

// JSON writes g as indented JSON with its schema version.
func JSON(w io.Writer, g graph.Graph) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(g)
}

type ids struct {
	tasks, locks, pkgs map[string]string
}

func number(g graph.Graph) ids {
	n := ids{tasks: map[string]string{}, locks: map[string]string{}, pkgs: map[string]string{}}
	for i, t := range g.Tasks {
		n.tasks[t.ID] = fmt.Sprintf("t%d", i)
	}
	for i, l := range g.Locks {
		n.locks[l.Name] = fmt.Sprintf("l%d", i)
	}
	for i, p := range g.Packages {
		n.pkgs[p.ImportPath] = fmt.Sprintf("p%d", i)
	}
	return n
}

func taskLabel(t graph.Task) string { return t.ID }

// DOT writes g as a Graphviz digraph.
func DOT(w io.Writer, g graph.Graph) error {
	n := number(g)
	var b strings.Builder
	fmt.Fprintf(&b, "digraph %s {\n  rankdir=LR;\n  node [shape=box];\n", dotQuote(g.Gate))
	for _, t := range g.Tasks {
		fmt.Fprintf(&b, "  %s [label=%s];\n", n.tasks[t.ID], dotQuote(taskLabel(t)))
	}
	for _, t := range g.Tasks {
		for _, need := range t.Needs {
			fmt.Fprintf(&b, "  %s -> %s;\n", n.tasks[t.ID], n.tasks[need])
		}
	}
	for _, l := range g.Locks {
		fmt.Fprintf(&b, "  %s [label=%s, shape=diamond];\n", n.locks[l.Name], dotQuote("lock "+l.Name))
		for _, id := range l.Tasks {
			fmt.Fprintf(&b, "  %s -> %s [style=dashed, arrowhead=none];\n", n.tasks[id], n.locks[l.Name])
		}
	}
	if len(g.Packages) > 0 {
		b.WriteString("  subgraph cluster_go {\n    label=\"go packages\";\n")
		for _, p := range g.Packages {
			fmt.Fprintf(&b, "    %s [label=%s, shape=ellipse];\n", n.pkgs[p.ImportPath], dotQuote(p.ImportPath))
		}
		b.WriteString("  }\n")
		for _, t := range g.Tasks {
			for _, p := range t.Packages {
				fmt.Fprintf(&b, "  %s -> %s [style=dotted, label=\"covers\"];\n", n.tasks[t.ID], n.pkgs[p])
			}
		}
		for _, p := range g.Packages {
			for _, q := range p.Imports {
				fmt.Fprintf(&b, "  %s -> %s;\n", n.pkgs[p.ImportPath], n.pkgs[q])
			}
		}
	}
	b.WriteString("}\n")
	_, err := io.WriteString(w, b.String())
	return err
}

// Mermaid writes g as a Mermaid flowchart.
func Mermaid(w io.Writer, g graph.Graph) error {
	n := number(g)
	var b strings.Builder
	b.WriteString("flowchart LR\n")
	for _, t := range g.Tasks {
		fmt.Fprintf(&b, "  %s[\"%s\"]\n", n.tasks[t.ID], mermaidText(taskLabel(t)))
	}
	for _, t := range g.Tasks {
		for _, need := range t.Needs {
			fmt.Fprintf(&b, "  %s --> %s\n", n.tasks[t.ID], n.tasks[need])
		}
	}
	for _, l := range g.Locks {
		fmt.Fprintf(&b, "  %s{{\"%s\"}}\n", n.locks[l.Name], mermaidText("lock "+l.Name))
		for _, id := range l.Tasks {
			fmt.Fprintf(&b, "  %s -.- %s\n", n.tasks[id], n.locks[l.Name])
		}
	}
	if len(g.Packages) > 0 {
		b.WriteString("  subgraph go[\"go packages\"]\n")
		for _, p := range g.Packages {
			fmt.Fprintf(&b, "    %s([\"%s\"])\n", n.pkgs[p.ImportPath], mermaidText(p.ImportPath))
		}
		b.WriteString("  end\n")
		for _, t := range g.Tasks {
			for _, p := range t.Packages {
				fmt.Fprintf(&b, "  %s -. covers .-> %s\n", n.tasks[t.ID], n.pkgs[p])
			}
		}
		for _, p := range g.Packages {
			for _, q := range p.Imports {
				fmt.Fprintf(&b, "  %s --> %s\n", n.pkgs[p.ImportPath], n.pkgs[q])
			}
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func dotQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
}

func mermaidText(s string) string {
	return strings.NewReplacer(`"`, "#quot;", "\n", " ").Replace(s)
}
