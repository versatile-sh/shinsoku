package envpat_test

import (
	"slices"
	"testing"

	"github.com/versatile-sh/shinsoku/core/envpat"
)

func TestMatchSelectsByWildcardAndExcludesByBang(t *testing.T) {
	cases := []struct {
		patterns []string
		name     string
		want     bool
	}{
		{[]string{"A"}, "A", true},
		{[]string{"A"}, "AB", false},
		{[]string{"A*"}, "A", true},
		{[]string{"A*"}, "ABC", true},
		{[]string{"*Z"}, "AZ", true},
		{[]string{"*Z"}, "ZA", false},
		{[]string{"A*B*C"}, "AxBxC", true},
		{[]string{"A*B*C"}, "ACB", false},
		{[]string{"A*A"}, "A", false},
		{[]string{"*"}, "ANY", true},
		{[]string{"A*", "!AB"}, "AB", false},
		{[]string{"!AB", "A*"}, "AB", false},
		{[]string{"A*", "!AB"}, "AC", true},
		{[]string{"!AB"}, "AC", false},
		{nil, "A", false},
	}
	for _, c := range cases {
		if got := envpat.Match(c.patterns, c.name); got != c.want {
			t.Errorf("Match(%v, %q) = %v, want %v", c.patterns, c.name, got, c.want)
		}
	}
}

func TestSelectWithoutAndStrictFilterEnvironments(t *testing.T) {
	environ := []string{"PATH=/bin", "HOME=/h", "A_1=x", "A_2=y", "B=z", "SHELL=sh"}
	if got := envpat.Select(environ, []string{"A_*", "!A_2"}); !slices.Equal(got, []string{"A_1=x"}) {
		t.Errorf("Select = %v", got)
	}
	if got := envpat.Without(environ, []string{"A_*"}); !slices.Equal(got, []string{"PATH=/bin", "HOME=/h", "B=z", "SHELL=sh"}) {
		t.Errorf("Without = %v", got)
	}
	if got := envpat.Without(environ, nil); !slices.Equal(got, environ) {
		t.Errorf("Without nil = %v", got)
	}
	if got := envpat.Strict(environ, []string{"A_1"}, []string{"B"}); !slices.Equal(got, []string{"PATH=/bin", "HOME=/h", "A_1=x", "B=z", "SHELL=sh"}) {
		t.Errorf("Strict = %v", got)
	}
}
