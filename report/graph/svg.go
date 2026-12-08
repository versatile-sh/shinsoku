package graph

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"github.com/versatile-sh/shinsoku/core/graph"
)

const (
	charWidth = 7
	padX      = 12
	boxHeight = 28
	rowGap    = 16
	colGap    = 56
	margin    = 16
)

type box struct {
	label, kind string
	col, row    int
	x, y, w     int
}

type link struct {
	from, to, style string
}

type layout struct {
	boxes  map[string]*box
	order  []string
	links  []link
	width  int
	height int
}

func depths(ids []string, next func(string) []string) map[string]int {
	depth := map[string]int{}
	busy := map[string]bool{}
	var visit func(string) int
	visit = func(id string) int {
		if d, ok := depth[id]; ok {
			return d
		}
		if busy[id] {
			return 0
		}
		busy[id] = true
		d := 0
		for _, n := range next(id) {
			d = max(d, visit(n)+1)
		}
		busy[id] = false
		depth[id] = d
		return d
	}
	for _, id := range ids {
		visit(id)
	}
	return depth
}

func place(g graph.Graph) layout {
	n := number(g)
	l := layout{boxes: map[string]*box{}}
	add := func(key, label, kind string, col int) {
		l.boxes[key] = &box{label: label, kind: kind, col: col, w: max(60, len(label)*charWidth+2*padX)}
		l.order = append(l.order, key)
	}
	needs := map[string][]string{}
	taskIDs := make([]string, 0, len(g.Tasks))
	for _, t := range g.Tasks {
		taskIDs = append(taskIDs, t.ID)
		needs[t.ID] = t.Needs
	}
	td := depths(taskIDs, func(id string) []string { return needs[id] })
	last := 0
	for _, t := range g.Tasks {
		add(n.tasks[t.ID], taskLabel(t), "task", td[t.ID])
		last = max(last, td[t.ID])
		for _, need := range t.Needs {
			l.links = append(l.links, link{from: n.tasks[t.ID], to: n.tasks[need], style: "need"})
		}
	}
	for _, lk := range g.Locks {
		add(n.locks[lk.Name], "lock "+lk.Name, "lock", last+1)
		for _, id := range lk.Tasks {
			l.links = append(l.links, link{from: n.tasks[id], to: n.locks[lk.Name], style: "lock"})
		}
	}
	imports := map[string][]string{}
	pkgIDs := make([]string, 0, len(g.Packages))
	for _, p := range g.Packages {
		pkgIDs = append(pkgIDs, p.ImportPath)
		imports[p.ImportPath] = p.Imports
	}
	pd := depths(pkgIDs, func(id string) []string { return imports[id] })
	for _, p := range g.Packages {
		add(n.pkgs[p.ImportPath], p.ImportPath, "package", pd[p.ImportPath])
		for _, q := range p.Imports {
			l.links = append(l.links, link{from: n.pkgs[p.ImportPath], to: n.pkgs[q], style: "import"})
		}
	}
	for _, t := range g.Tasks {
		for _, p := range t.Packages {
			l.links = append(l.links, link{from: n.tasks[t.ID], to: n.pkgs[p], style: "covers"})
		}
	}
	l.arrange()
	return l
}

func (l *layout) arrange() {
	type slot struct{ band, col int }
	rows := map[slot]int{}
	widths := map[slot]int{}
	bandRows := map[int]int{}
	cols := 0
	for _, key := range l.order {
		b := l.boxes[key]
		s := slot{band: band(b.kind), col: b.col}
		b.row = rows[s]
		rows[s]++
		widths[slot{col: b.col}] = max(widths[slot{col: b.col}], b.w)
		bandRows[s.band] = max(bandRows[s.band], rows[s])
		cols = max(cols, b.col+1)
	}
	x := make([]int, cols+1)
	x[0] = margin
	for c := range cols {
		x[c+1] = x[c] + widths[slot{col: c}] + colGap
	}
	top := []int{margin, margin + bandRows[0]*(boxHeight+rowGap) + colGap/2}
	for _, b := range l.boxes {
		b.x = x[b.col]
		b.y = top[band(b.kind)] + b.row*(boxHeight+rowGap)
		l.width = max(l.width, b.x+b.w+margin)
		l.height = max(l.height, b.y+boxHeight+margin)
	}
}

func band(kind string) int {
	if kind == "package" {
		return 1
	}
	return 0
}

func esc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func (l layout) svg(title string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" font-family="ui-monospace, monospace" font-size="12">`+"\n", l.width, l.height, l.width, l.height)
	fmt.Fprintf(&b, "<title>%s</title>\n", esc(title))
	b.WriteString(`<defs><marker id="arrow" viewBox="0 0 10 10" refX="10" refY="5" markerWidth="8" markerHeight="8" orient="auto-start-reverse"><path d="M0,0 L10,5 L0,10 z" fill="#555"/></marker></defs>` + "\n")
	for _, e := range l.links {
		from, to := l.boxes[e.from], l.boxes[e.to]
		x1, x2 := from.x+from.w, to.x
		if to.x+to.w <= from.x {
			x1, x2 = from.x, to.x+to.w
		}
		attrs := `stroke="#555" marker-end="url(#arrow)"`
		switch e.style {
		case "lock":
			attrs = `stroke="#999" stroke-dasharray="4 3"`
		case "covers":
			attrs = `stroke="#999" stroke-dasharray="1 3" marker-end="url(#arrow)"`
		}
		fmt.Fprintf(&b, `<line class="%s" x1="%d" y1="%d" x2="%d" y2="%d" %s/>`+"\n", e.style, x1, from.y+boxHeight/2, x2, to.y+boxHeight/2, attrs)
	}
	for _, key := range l.order {
		bx := l.boxes[key]
		radius, fill := 3, "#eef3fb"
		switch bx.kind {
		case "lock":
			fill = "#fbf1e6"
		case "package":
			radius, fill = boxHeight/2, "#eef8ee"
		}
		fmt.Fprintf(&b, `<g class="%s"><rect x="%d" y="%d" width="%d" height="%d" rx="%d" fill="%s" stroke="#333"/><text x="%d" y="%d" text-anchor="middle" dominant-baseline="central">%s</text></g>`+"\n",
			bx.kind, bx.x, bx.y, bx.w, boxHeight, radius, fill, bx.x+bx.w/2, bx.y+boxHeight/2, esc(bx.label))
	}
	b.WriteString("</svg>\n")
	return b.String()
}

// SVG writes g as a standalone SVG drawing, laid out in columns by depth, with no external renderer.
func SVG(w io.Writer, g graph.Graph) error {
	_, err := io.WriteString(w, place(g).svg("graph "+g.Gate))
	return err
}

// HTML writes g as a self-contained page that embeds the SVG drawing and fetches nothing.
func HTML(w io.Writer, g graph.Graph) error {
	title := esc("graph " + g.Gate)
	page := "<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\"/>\n<title>" + title + "</title>\n" +
		"<style>body{margin:24px;font-family:system-ui,sans-serif;background:#fff;color:#222}svg{max-width:100%;height:auto}</style>\n" +
		"</head>\n<body>\n<h1>" + title + "</h1>\n" + place(g).svg("graph "+g.Gate) + "</body>\n</html>\n"
	_, err := io.WriteString(w, page)
	return err
}
