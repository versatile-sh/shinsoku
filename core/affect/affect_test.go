package affect_test

import (
	"testing"

	"github.com/versatile-sh/shinsoku/core/affect"
)

func TestGlobs(t *testing.T) {
	cases := []struct {
		globs []string
		file  string
		want  bool
	}{
		{[]string{"**/*.go"}, "main.go", true},
		{[]string{"**/*.go"}, "a/b/c.go", true},
		{[]string{"*.go"}, "a/c.go", false},
		{[]string{"src/**"}, "src/a/b.ts", true},
		{[]string{"src/**"}, "srcx/a.ts", false},
		{[]string{"src/"}, "src/a/b.ts", true},
		{[]string{"./docs/*.md"}, "docs/a.md", true},
		{[]string{"a/**/z.txt"}, "a/z.txt", true},
		{[]string{"a/**/z.txt"}, "a/b/c/z.txt", true},
		{[]string{"**/*.go", "!**/*_test.go"}, "a/x_test.go", false},
		{[]string{"**/*.go", "!**/*_test.go"}, "a/x.go", true},
		{[]string{"**/*.go", "!gen/**", "gen/keep.go"}, "gen/keep.go", true},
		{[]string{"!docs/**"}, "a.go", false},
		{[]string{"cmd/?/main.go"}, "cmd/x/main.go", true},
		{[]string{"[ab].txt"}, "b.txt", true},
	}
	for _, c := range cases {
		p, err := affect.Compile(c.globs)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := p.Match(c.file); got != c.want {
			t.Errorf("%v on %s: got %v, want %v", c.globs, c.file, got, c.want)
		}
	}
	for _, bad := range []string{"", "/abs/**", "[ab"} {
		if _, err := affect.Compile([]string{bad}); err == nil {
			t.Errorf("Compile(%q) must fail", bad)
		}
	}
}
