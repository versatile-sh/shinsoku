// Package boundary checks the boundaries of a JS workspace: imports that leave their package or name a package the
// package does not declare, and tag rules on the dependencies and dependents of a package. Pure: files come as bytes.
package boundary

import (
	"strings"
)

// IgnoreMarker in a comment right before an import leaves that import unchecked.
const IgnoreMarker = "@boundaries-ignore"

// Import is one module specifier a source file names: Spec as written, the Line of the specifier, Type for a type-only
// import or re-export, and Ignored when an IgnoreMarker comment precedes it.
type Import struct {
	Spec    string
	Line    int
	Type    bool
	Ignored bool
}

type token struct {
	kind byte
	text string
	line int
}

const (
	tokIdent  = 'i'
	tokString = 's'
	tokPunct  = 'p'
	tokNumber = 'n'
)

var regexAfter = map[string]bool{"return": true, "typeof": true, "case": true, "do": true, "else": true, "in": true, "instanceof": true, "new": true, "delete": true, "void": true, "throw": true, "yield": true, "await": true}

type lexer struct {
	src     []byte
	at      int
	line    int
	prev    token
	ignored int
}

// Scan returns the imports of JS or TS source: static imports, re-exports, require calls and dynamic imports with a
// string literal. Comments, strings, template literals and regular expressions never yield one.
func Scan(src []byte) []Import {
	lx := &lexer{src: src, line: 1, ignored: -1}
	var toks []token
	var marks []int
	for {
		t, ok := lx.next()
		if !ok {
			break
		}
		toks = append(toks, t)
		marks = append(marks, lx.ignored)
	}
	var out []Import
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind != tokIdent || (i > 0 && toks[i-1].kind == tokPunct && toks[i-1].text == ".") {
			continue
		}
		ignored := marks[i] >= 0 && (marks[i] == t.line-1 || marks[i] == t.line)
		var spec token
		var typ, found bool
		switch t.text {
		case "import":
			spec, typ, found = staticImport(toks, i+1)
		case "export":
			spec, typ, found = reExport(toks, i+1)
		case "require":
			spec, found = call(toks, i+1)
		}
		if found {
			out = append(out, Import{Spec: spec.text, Line: spec.line, Type: typ, Ignored: ignored})
		}
	}
	return out
}

func at(toks []token, i int) token {
	if i < len(toks) {
		return toks[i]
	}
	return token{}
}

func call(toks []token, i int) (token, bool) {
	if at(toks, i).text == "(" && at(toks, i+1).kind == tokString && at(toks, i+2).text == ")" {
		return toks[i+1], true
	}
	return token{}, false
}

func staticImport(toks []token, i int) (token, bool, bool) {
	next := at(toks, i)
	switch {
	case next.kind == tokString:
		return next, false, true
	case next.text == "(":
		spec, ok := call(toks, i)
		return spec, false, ok
	case next.text == ".":
		return token{}, false, false
	}
	typ := next.text == "type" && at(toks, i+1).kind != tokString && at(toks, i+1).text != "from" && at(toks, i+1).text != ","
	return fromClause(toks, i, typ)
}

func reExport(toks []token, i int) (token, bool, bool) {
	typ := false
	if at(toks, i).text == "type" {
		typ = true
		i++
	}
	if next := at(toks, i).text; next != "*" && next != "{" {
		return token{}, false, false
	}
	return fromClause(toks, i, typ)
}

func fromClause(toks []token, i int, typ bool) (token, bool, bool) {
	for depth := 0; i < len(toks); i++ {
		t := toks[i]
		switch {
		case t.kind == tokPunct && t.text == "{":
			depth++
		case t.kind == tokPunct && t.text == "}":
			depth--
		case t.kind == tokPunct && (t.text == ";" || t.text == "(" || t.text == "="):
			return token{}, false, false
		case depth == 0 && t.kind == tokIdent && (t.text == "import" || t.text == "export"):
			return token{}, false, false
		case depth == 0 && t.kind == tokIdent && t.text == "from" && at(toks, i+1).kind == tokString:
			return toks[i+1], typ, true
		case depth == 0 && t.kind == tokString:
			return token{}, false, false
		}
	}
	return token{}, false, false
}

func (lx *lexer) next() (token, bool) {
	for lx.at < len(lx.src) {
		c := lx.src[lx.at]
		switch {
		case c == '\n':
			lx.line++
			lx.at++
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			lx.at++
		case c == '/' && lx.peek(1) == '/':
			end := lx.at
			for end < len(lx.src) && lx.src[end] != '\n' {
				end++
			}
			lx.comment(lx.src[lx.at:end], lx.line)
			lx.at = end
		case c == '/' && lx.peek(1) == '*':
			lx.blockComment()
		case c == '\'' || c == '"':
			return lx.emit(lx.quoted(c)), true
		case c == '`':
			lx.template()
			return lx.emit(token{kind: tokPunct, text: "`", line: lx.line}), true
		case c == '/' && lx.regexAllowed():
			lx.regex()
			return lx.emit(token{kind: tokPunct, text: "/re/", line: lx.line}), true
		case c >= '0' && c <= '9':
			start := lx.at
			for lx.at < len(lx.src) && (isIdentPart(lx.src[lx.at]) || lx.src[lx.at] == '.') {
				lx.at++
			}
			return lx.emit(token{kind: tokNumber, text: string(lx.src[start:lx.at]), line: lx.line}), true
		case isIdentStart(c):
			start := lx.at
			for lx.at < len(lx.src) && isIdentPart(lx.src[lx.at]) {
				lx.at++
			}
			return lx.emit(token{kind: tokIdent, text: string(lx.src[start:lx.at]), line: lx.line}), true
		default:
			lx.at++
			return lx.emit(token{kind: tokPunct, text: string(c), line: lx.line}), true
		}
	}
	return token{}, false
}

func (lx *lexer) emit(t token) token {
	lx.prev = t
	return t
}

func (lx *lexer) peek(n int) byte {
	if lx.at+n < len(lx.src) {
		return lx.src[lx.at+n]
	}
	return 0
}

func (lx *lexer) comment(text []byte, line int) {
	if lx.prev.kind != 0 && lx.prev.line == line {
		return
	}
	if strings.Contains(string(text), IgnoreMarker) {
		lx.ignored = lx.line
	}
}

func (lx *lexer) blockComment() {
	start, line := lx.at, lx.line
	lx.at += 2
	for lx.at < len(lx.src) && !(lx.src[lx.at] == '*' && lx.peek(1) == '/') {
		if lx.src[lx.at] == '\n' {
			lx.line++
		}
		lx.at++
	}
	lx.at = min(lx.at+2, len(lx.src))
	lx.comment(lx.src[start:lx.at], line)
}

func (lx *lexer) quoted(q byte) token {
	line := lx.line
	lx.at++
	var b strings.Builder
	for lx.at < len(lx.src) {
		c := lx.src[lx.at]
		switch {
		case c == q:
			lx.at++
			return token{kind: tokString, text: b.String(), line: line}
		case c == '\n':
			return token{kind: tokPunct, text: "unterminated", line: line}
		case c == '\\' && lx.at+1 < len(lx.src):
			if lx.src[lx.at+1] == '\n' {
				lx.line++
			}
			b.WriteByte(lx.src[lx.at+1])
			lx.at += 2
			continue
		}
		b.WriteByte(c)
		lx.at++
	}
	return token{kind: tokPunct, text: "unterminated", line: line}
}

func (lx *lexer) template() {
	lx.at++
	for lx.at < len(lx.src) {
		c := lx.src[lx.at]
		switch {
		case c == '`':
			lx.at++
			return
		case c == '\\':
			if lx.peek(1) == '\n' {
				lx.line++
			}
			lx.at++
		case c == '\n':
			lx.line++
		case c == '$' && lx.peek(1) == '{':
			lx.at += 2
			lx.expression()
			continue
		}
		lx.at++
	}
}

func (lx *lexer) expression() {
	lx.prev = token{kind: tokPunct, text: "{", line: lx.line}
	for depth := 1; ; {
		t, ok := lx.next()
		switch {
		case !ok:
			return
		case t.kind == tokPunct && t.text == "{":
			depth++
		case t.kind == tokPunct && t.text == "}":
			depth--
			if depth == 0 {
				return
			}
		}
	}
}

func (lx *lexer) regexAllowed() bool {
	p := lx.prev
	switch p.kind {
	case 0:
		return true
	case tokIdent:
		return regexAfter[p.text]
	case tokString, tokNumber:
		return false
	}
	return p.text != ")" && p.text != "]" && p.text != "}" && p.text != "`" && p.text != "/re/"
}

func (lx *lexer) regex() {
	lx.at++
	class := false
	for lx.at < len(lx.src) {
		c := lx.src[lx.at]
		switch {
		case c == '\n':
			return
		case c == '\\':
			lx.at++
		case c == '[':
			class = true
		case c == ']':
			class = false
		case c == '/' && !class:
			lx.at++
			for lx.at < len(lx.src) && isIdentPart(lx.src[lx.at]) {
				lx.at++
			}
			return
		}
		lx.at++
	}
}

func isIdentStart(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || c >= '0' && c <= '9'
}
