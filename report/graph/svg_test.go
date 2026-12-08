package graph_test

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"

	coregraph "github.com/versatile-sh/shinsoku/core/graph"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/report/graph"
)

type drawing struct {
	groups map[string][]string
	rects  []rect
	lines  map[string]int
	attrs  []string
	root   string
}

type rect struct{ x, y, w, h int }

func parse(t *testing.T, data []byte) drawing {
	t.Helper()
	d := drawing{groups: map[string][]string{}, lines: map[string]int{}}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	var class string
	var inText bool
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("not well-formed XML: %v\n%s", err, data)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			if d.root == "" {
				d.root = el.Name.Local
			}
			get := func(name string) string {
				for _, a := range el.Attr {
					if a.Name.Local == name {
						return a.Value
					}
				}
				return ""
			}
			for _, a := range el.Attr {
				d.attrs = append(d.attrs, a.Name.Local+"="+a.Value)
			}
			switch el.Name.Local {
			case "g":
				class = get("class")
			case "rect":
				n := func(k string) int {
					v, err := strconv.Atoi(get(k))
					if err != nil {
						t.Fatalf("rect %s=%q: %v", k, get(k), err)
					}
					return v
				}
				d.rects = append(d.rects, rect{n("x"), n("y"), n("width"), n("height")})
			case "line":
				d.lines[get("class")]++
			case "text":
				inText = true
			}
		case xml.CharData:
			if inText {
				d.groups[class] = append(d.groups[class], string(el))
			}
		case xml.EndElement:
			if el.Name.Local == "text" {
				inText = false
			}
		}
	}
	return d
}

func render(t *testing.T, g coregraph.Graph, format string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := graph.Write(&buf, g, format); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSVGDrawsEveryNodeAndEdgeWithoutOverlap(t *testing.T) {
	d := parse(t, render(t, fixture(t, true), graph.FormatSVG))
	if d.root != "svg" {
		t.Fatalf("root %q, want svg", d.root)
	}
	if got := d.groups["task"]; !slices.Equal(got, []string{"build", "e2e:ui.v2", "lint", "test"}) {
		t.Errorf("task labels %q", got)
	}
	if got := d.groups["lock"]; !slices.Equal(got, []string{"lock gocache"}) {
		t.Errorf("lock labels %q", got)
	}
	if got := d.groups["package"]; len(got) != 3 {
		t.Errorf("package labels %q, want 3", got)
	}
	if d.lines["need"] != 3 || d.lines["lock"] != 2 || d.lines["covers"] != 3 || d.lines["import"] != 2 {
		t.Errorf("edges %v, want need 3, lock 2, covers 3, import 2", d.lines)
	}
	for i, a := range d.rects {
		for _, b := range d.rects[i+1:] {
			if a.x < b.x+b.w && b.x < a.x+a.w && a.y < b.y+b.h && b.y < a.y+a.h {
				t.Errorf("boxes %+v and %+v overlap", a, b)
			}
		}
	}
}

func TestSVGEscapesLabels(t *testing.T) {
	odd := `x<y>&"z"`
	g, err := coregraph.Build(port.Gate{Name: "check", Steps: []port.Step{{ID: "t", Run: []string{"true"}}}},
		&coregraph.GoLevel{Covers: map[string][]string{"t": {odd}}, Imports: map[string][]string{odd: nil}})
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{graph.FormatSVG, graph.FormatHTML} {
		d := parse(t, render(t, g, format))
		if got := d.groups["package"]; !slices.Equal(got, []string{odd}) {
			t.Errorf("%s: label %q, want the raw path back", format, got)
		}
	}
}

func TestHTMLIsOneWellFormedPageThatFetchesNothing(t *testing.T) {
	data := render(t, fixture(t, false), graph.FormatHTML)
	if !bytes.HasPrefix(data, []byte("<!DOCTYPE html>")) {
		t.Fatalf("no doctype:\n%s", data)
	}
	d := parse(t, data)
	if d.root != "html" || len(d.groups["task"]) != 4 {
		t.Fatalf("root %q, tasks %q", d.root, d.groups["task"])
	}
	for _, a := range d.attrs {
		name, value, _ := strings.Cut(a, "=")
		if name == "src" || name == "href" || (strings.Contains(value, "://") && name != "xmlns") {
			t.Errorf("the page references %s", a)
		}
	}
	for _, tag := range []string{"<script", "<link", "<img", "@import", "url(http"} {
		if bytes.Contains(data, []byte(tag)) {
			t.Errorf("the page holds %s", tag)
		}
	}
}

func TestSVGAndHTMLRenderTheSameBytesTwice(t *testing.T) {
	g := fixture(t, true)
	for _, format := range []string{graph.FormatSVG, graph.FormatHTML} {
		if !bytes.Equal(render(t, g, format), render(t, g, format)) {
			t.Errorf("%s: two renders differ", format)
		}
	}
}
