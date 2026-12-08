package gotest

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/doc"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

type testFiles struct {
	Dir          string
	TestGoFiles  []string
	XTestGoFiles []string
}

func (g *Go) declared(ctx context.Context, dir, pkg string) ([]string, error) {
	out, err := g.run.Run(ctx, dir, "go", "list", "-json=Dir,TestGoFiles,XTestGoFiles", pkg)
	if err != nil {
		return nil, fmt.Errorf("go list the test files of %s: %w", pkg, err)
	}
	var files testFiles
	if err := json.Unmarshal(out, &files); err != nil {
		return nil, fmt.Errorf("go list the test files of %s: %w", pkg, err)
	}
	var tests, fuzz, examples []string
	fset := token.NewFileSet()
	for _, name := range append(files.TestGoFiles, files.XTestGoFiles...) {
		f, err := parser.ParseFile(fset, filepath.Join(files.Dir, name), nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", name, err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || mainFunc(fn) {
				continue
			}
			switch n := fn.Name.Name; {
			case isTest(n, "Test"):
				tests = append(tests, n)
			case isTest(n, "Fuzz"):
				fuzz = append(fuzz, n)
			}
		}
		for _, e := range doc.Examples(f) {
			if e.Output != "" || e.EmptyOutput {
				examples = append(examples, "Example"+e.Name)
			}
		}
	}
	return dedupe(tests, fuzz, examples), nil
}

func dedupe(lists ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, list := range lists {
		for _, n := range list {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	return out
}

func isTest(name, prefix string) bool {
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	if len(name) == len(prefix) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(name[len(prefix):])
	return !unicode.IsLower(r)
}

func mainFunc(fn *ast.FuncDecl) bool {
	if fn.Name.Name != "TestMain" || fn.Type.Params == nil || len(fn.Type.Params.List) != 1 {
		return false
	}
	star, ok := fn.Type.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "M"
}
