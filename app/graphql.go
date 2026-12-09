package app

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

type gqlLocation struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

type gqlError struct {
	Message   string        `json:"message"`
	Locations []gqlLocation `json:"locations,omitempty"`
	Path      []any         `json:"path,omitempty"`
}

func (e gqlError) Error() string { return e.Message }

type gqlValue struct {
	kind  string
	text  string
	list  []gqlValue
	obj   []gqlArg
	loc   gqlLocation
	value any
}

const (
	gqlVariable = "variable"
	gqlLiteral  = "literal"
	gqlEnum     = "enum"
	gqlList     = "list"
	gqlObject   = "object"
)

type gqlArg struct {
	name  string
	value gqlValue
}

type gqlSelection struct {
	alias    string
	name     string
	args     []gqlArg
	sel      []gqlSelection
	onType   string
	fragment bool
	loc      gqlLocation
}

func (s gqlSelection) key() string {
	if s.alias != "" {
		return s.alias
	}
	return s.name
}

type gqlVarDef struct {
	name     string
	typ      string
	required bool
	def      *gqlValue
}

type gqlDocument struct {
	vars []gqlVarDef
	sel  []gqlSelection
}

type gqlToken struct {
	kind string
	text string
	loc  gqlLocation
}

const (
	gqlMaxQuery   = 256 << 10
	gqlMaxDepth   = 64
	gqlMaxFields  = 2000
	gqlMaxAliases = 100
)

const (
	tokName   = "name"
	tokPunct  = "punct"
	tokString = "string"
	tokNumber = "number"
	tokEOF    = "end of the query"
)

func gqlLex(src string) ([]gqlToken, error) {
	src = strings.TrimPrefix(src, "\ufeff")
	if len(src) > gqlMaxQuery {
		return nil, gqlError{Message: fmt.Sprintf("the query is longer than %d KiB", gqlMaxQuery>>10)}
	}
	var out []gqlToken
	line, start := 1, 0
	counted, col := 0, 0
	at := func(i int) gqlLocation {
		if counted < start {
			counted, col = start, 0
		}
		col += utf8.RuneCountInString(src[counted:i])
		counted = i
		return gqlLocation{Line: line, Column: col + 1}
	}
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '\n':
			i++
			line, start = line+1, i
		case c == ' ' || c == '\t' || c == '\r' || c == ',':
			i++
		case c == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case strings.HasPrefix(src[i:], "..."):
			out = append(out, gqlToken{tokPunct, "...", at(i)})
			i += 3
		case strings.ContainsRune("!$():=@[]{}|", rune(c)):
			out = append(out, gqlToken{tokPunct, string(c), at(i)})
			i++
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			j := i
			for j < len(src) && (src[j] == '_' || src[j] >= 'a' && src[j] <= 'z' || src[j] >= 'A' && src[j] <= 'Z' || src[j] >= '0' && src[j] <= '9') {
				j++
			}
			out = append(out, gqlToken{tokName, src[i:j], at(i)})
			i = j
		case c == '-' || c >= '0' && c <= '9':
			j := i + 1
			for j < len(src) && strings.ContainsRune("0123456789.eE+-", rune(src[j])) {
				j++
			}
			out = append(out, gqlToken{tokNumber, src[i:j], at(i)})
			i = j
		case c == '"':
			if strings.HasPrefix(src[i:], `"""`) {
				return nil, gqlError{Message: "block strings are not supported (fix: use a plain \"string\")", Locations: []gqlLocation{at(i)}}
			}
			j := i + 1
			for j < len(src) && src[j] != '"' && src[j] != '\n' {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(src) || src[j] != '"' {
				return nil, gqlError{Message: "unterminated string", Locations: []gqlLocation{at(i)}}
			}
			var text string
			if err := json.Unmarshal([]byte(src[i:j+1]), &text); err != nil {
				return nil, gqlError{Message: "invalid string " + src[i:j+1], Locations: []gqlLocation{at(i)}}
			}
			out = append(out, gqlToken{tokString, text, at(i)})
			i = j + 1
		default:
			r, _ := utf8.DecodeRuneInString(src[i:])
			return nil, gqlError{Message: fmt.Sprintf("unexpected character %q", r), Locations: []gqlLocation{at(i)}}
		}
	}
	out = append(out, gqlToken{kind: tokEOF, loc: at(len(src))})
	return out, nil
}

type gqlParser struct {
	toks    []gqlToken
	pos     int
	depth   int
	fields  int
	aliases int
}

func (p *gqlParser) enter() error {
	p.depth++
	if p.depth > gqlMaxDepth {
		return gqlError{Message: fmt.Sprintf("the query nests deeper than %d levels", gqlMaxDepth), Locations: []gqlLocation{p.peek().loc}}
	}
	return nil
}

func (p *gqlParser) leave() { p.depth-- }

func (p *gqlParser) peek() gqlToken { return p.toks[p.pos] }

func (p *gqlParser) next() gqlToken {
	t := p.toks[p.pos]
	if t.kind != tokEOF {
		p.pos++
	}
	return t
}

func (p *gqlParser) is(kind, text string) bool {
	t := p.peek()
	return t.kind == kind && (text == "" || t.text == text)
}

func (p *gqlParser) fail(t gqlToken, want string) error {
	got := t.text
	if t.kind == tokEOF {
		got = tokEOF
	}
	return gqlError{Message: fmt.Sprintf("expected %s, found %s", want, strconv.Quote(got)), Locations: []gqlLocation{t.loc}}
}

func (p *gqlParser) expect(kind, text string) (gqlToken, error) {
	if !p.is(kind, text) {
		want := text
		if want == "" {
			want = kind
		}
		return gqlToken{}, p.fail(p.peek(), want)
	}
	return p.next(), nil
}

func parseGraphQL(src string) (gqlDocument, error) {
	toks, err := gqlLex(src)
	if err != nil {
		return gqlDocument{}, err
	}
	p := &gqlParser{toks: toks}
	var doc gqlDocument
	if p.is(tokName, "") {
		op := p.next()
		if op.text != "query" {
			return gqlDocument{}, gqlError{Message: fmt.Sprintf("only query operations are supported, not %s", op.text), Locations: []gqlLocation{op.loc}}
		}
		if p.is(tokName, "") {
			p.next()
		}
		if p.is(tokPunct, "(") {
			if doc.vars, err = p.varDefs(); err != nil {
				return gqlDocument{}, err
			}
		}
	}
	if doc.sel, err = p.selectionSet(); err != nil {
		return gqlDocument{}, err
	}
	if t := p.peek(); t.kind != tokEOF {
		if t.text == "fragment" || t.text == "query" || t.text == "{" {
			return gqlDocument{}, gqlError{Message: "one query operation per request, and no named fragments", Locations: []gqlLocation{t.loc}}
		}
		return gqlDocument{}, p.fail(t, tokEOF)
	}
	return doc, nil
}

func (p *gqlParser) varDefs() ([]gqlVarDef, error) {
	p.next()
	var defs []gqlVarDef
	for !p.is(tokPunct, ")") {
		if _, err := p.expect(tokPunct, "$"); err != nil {
			return nil, err
		}
		name, err := p.expect(tokName, "")
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tokPunct, ":"); err != nil {
			return nil, err
		}
		typ, required, err := p.typeRef()
		if err != nil {
			return nil, err
		}
		d := gqlVarDef{name: name.text, typ: typ, required: required}
		if p.is(tokPunct, "=") {
			p.next()
			v, err := p.value(true)
			if err != nil {
				return nil, err
			}
			d.def = &v
		}
		defs = append(defs, d)
	}
	p.next()
	return defs, nil
}

func (p *gqlParser) typeRef() (string, bool, error) {
	if err := p.enter(); err != nil {
		return "", false, err
	}
	defer p.leave()
	var typ string
	if p.is(tokPunct, "[") {
		p.next()
		inner, innerReq, err := p.typeRef()
		if err != nil {
			return "", false, err
		}
		if _, err := p.expect(tokPunct, "]"); err != nil {
			return "", false, err
		}
		typ = "[" + inner
		if innerReq {
			typ += "!"
		}
		typ += "]"
	} else {
		t, err := p.expect(tokName, "")
		if err != nil {
			return "", false, err
		}
		typ = t.text
	}
	if p.is(tokPunct, "!") {
		p.next()
		return typ, true, nil
	}
	return typ, false, nil
}

func (p *gqlParser) selectionSet() ([]gqlSelection, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	if _, err := p.expect(tokPunct, "{"); err != nil {
		return nil, err
	}
	var out []gqlSelection
	for !p.is(tokPunct, "}") {
		if p.is(tokEOF, "") {
			return nil, p.fail(p.peek(), "}")
		}
		s, err := p.selection()
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, gqlError{Message: "a selection set selects at least one field", Locations: []gqlLocation{p.peek().loc}}
	}
	p.next()
	return out, nil
}

func (p *gqlParser) selection() (gqlSelection, error) {
	if p.is(tokPunct, "...") {
		t := p.next()
		if !p.is(tokName, "on") {
			return gqlSelection{}, gqlError{Message: "named fragment spreads are not supported (fix: an inline fragment, ... on Type { field })", Locations: []gqlLocation{t.loc}}
		}
		p.next()
		typ, err := p.expect(tokName, "")
		if err != nil {
			return gqlSelection{}, err
		}
		sel, err := p.selectionSet()
		if err != nil {
			return gqlSelection{}, err
		}
		return gqlSelection{fragment: true, onType: typ.text, sel: sel, loc: t.loc}, nil
	}
	name, err := p.expect(tokName, "")
	if err != nil {
		return gqlSelection{}, p.fail(p.peek(), "a field")
	}
	s := gqlSelection{name: name.text, loc: name.loc}
	if p.fields++; p.fields > gqlMaxFields {
		return gqlSelection{}, gqlError{Message: fmt.Sprintf("the query selects more than %d fields", gqlMaxFields), Locations: []gqlLocation{name.loc}}
	}
	if p.is(tokPunct, ":") {
		p.next()
		if p.aliases++; p.aliases > gqlMaxAliases {
			return gqlSelection{}, gqlError{Message: fmt.Sprintf("the query holds more than %d aliases", gqlMaxAliases), Locations: []gqlLocation{name.loc}}
		}
		field, err := p.expect(tokName, "")
		if err != nil {
			return gqlSelection{}, err
		}
		s.alias, s.name, s.loc = name.text, field.text, field.loc
	}
	if p.is(tokPunct, "(") {
		if s.args, err = p.arguments(); err != nil {
			return gqlSelection{}, err
		}
	}
	if p.is(tokPunct, "@") {
		return gqlSelection{}, gqlError{Message: "directives are not supported", Locations: []gqlLocation{p.peek().loc}}
	}
	if p.is(tokPunct, "{") {
		if s.sel, err = p.selectionSet(); err != nil {
			return gqlSelection{}, err
		}
	}
	return s, nil
}

func (p *gqlParser) arguments() ([]gqlArg, error) {
	p.next()
	var args []gqlArg
	for !p.is(tokPunct, ")") {
		name, err := p.expect(tokName, "")
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tokPunct, ":"); err != nil {
			return nil, err
		}
		v, err := p.value(false)
		if err != nil {
			return nil, err
		}
		args = append(args, gqlArg{name: name.text, value: v})
	}
	p.next()
	return args, nil
}

func (p *gqlParser) value(constant bool) (gqlValue, error) {
	if err := p.enter(); err != nil {
		return gqlValue{}, err
	}
	defer p.leave()
	t := p.next()
	switch {
	case t.kind == tokPunct && t.text == "$" && !constant:
		name, err := p.expect(tokName, "")
		if err != nil {
			return gqlValue{}, err
		}
		return gqlValue{kind: gqlVariable, text: name.text, loc: t.loc}, nil
	case t.kind == tokString:
		return gqlValue{kind: gqlLiteral, value: t.text, loc: t.loc}, nil
	case t.kind == tokNumber:
		if n, err := strconv.ParseInt(t.text, 10, 64); err == nil {
			return gqlValue{kind: gqlLiteral, value: n, loc: t.loc}, nil
		}
		f, err := strconv.ParseFloat(t.text, 64)
		if err != nil {
			return gqlValue{}, gqlError{Message: "invalid number " + t.text, Locations: []gqlLocation{t.loc}}
		}
		return gqlValue{kind: gqlLiteral, value: f, loc: t.loc}, nil
	case t.kind == tokName:
		switch t.text {
		case "true", "false":
			return gqlValue{kind: gqlLiteral, value: t.text == "true", loc: t.loc}, nil
		case "null":
			return gqlValue{kind: gqlLiteral, loc: t.loc}, nil
		}
		return gqlValue{kind: gqlEnum, text: t.text, loc: t.loc}, nil
	case t.kind == tokPunct && t.text == "[":
		v := gqlValue{kind: gqlList, loc: t.loc}
		for !p.is(tokPunct, "]") {
			if p.is(tokEOF, "") {
				return gqlValue{}, p.fail(p.peek(), "]")
			}
			item, err := p.value(constant)
			if err != nil {
				return gqlValue{}, err
			}
			v.list = append(v.list, item)
		}
		p.next()
		return v, nil
	case t.kind == tokPunct && t.text == "{":
		v := gqlValue{kind: gqlObject, loc: t.loc}
		p.pos--
		args, err := p.objectFields(constant)
		if err != nil {
			return gqlValue{}, err
		}
		v.obj = args
		return v, nil
	}
	return gqlValue{}, p.fail(t, "a value")
}

func (p *gqlParser) objectFields(constant bool) ([]gqlArg, error) {
	p.next()
	var fields []gqlArg
	for !p.is(tokPunct, "}") {
		name, err := p.expect(tokName, "")
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tokPunct, ":"); err != nil {
			return nil, err
		}
		v, err := p.value(constant)
		if err != nil {
			return nil, err
		}
		fields = append(fields, gqlArg{name: name.text, value: v})
	}
	p.next()
	return fields, nil
}
