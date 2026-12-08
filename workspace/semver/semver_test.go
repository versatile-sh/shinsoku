package semver_test

import (
	"testing"

	"github.com/versatile-sh/shinsoku/workspace/semver"
)

func TestRangeMatchesLikeNpm(t *testing.T) {
	cases := []struct {
		rng, version string
		want         bool
	}{
		{"*", "1.0.0", true},
		{"", "1.0.0", true},
		{"x", "3.1.4", true},
		{"^1.0.0", "1.9.9", true},
		{"^1.0.0", "2.0.0", false},
		{"^1.0.0", "1.1.0-beta.1", false},
		{"^1.0.0-beta.0", "1.0.0-beta.3", true},
		{"^1.0.0-beta.0", "1.0.1-beta.3", false},
		{"^0.2.3", "0.2.9", true},
		{"^0.2.3", "0.3.0", false},
		{"^0.0.3", "0.0.4", false},
		{"^1", "1.5.0", true},
		{"^2.0.0", "1.0.0", false},
		{"~1.2.0", "1.2.5", true},
		{"~1.2.0", "1.3.0", false},
		{"~1", "1.9.0", true},
		{"1.x", "1.0.0", true},
		{"1.x", "2.0.0", false},
		{"1", "1.0.0", true},
		{"=1.0.0", "1.0.0", true},
		{"v1.0.0", "1.0.0", true},
		{"1.0.0", "1.0.1", false},
		{">=1.0.0 <2.0.0", "1.0.0", true},
		{">= 1.0.0", "1.0.0", true},
		{">1.0.0", "1.0.0", false},
		{">1.2", "1.3.0", true},
		{">1.2", "1.2.9", false},
		{"<=1.0.0 || 3", "1.0.0", true},
		{"<=1.0.0 || 3", "2.0.0", false},
		{"<=1.0.0 || 3", "3.4.0", true},
		{"1.0.0 - 2", "2.9.9", true},
		{"1.0.0 - 2", "3.0.0", false},
		{"1.0.0 - 1.5.0", "1.5.0", true},
		{"^1.0.0 || ^2.0.0", "1.0.0", true},
	}
	for _, c := range cases {
		r, err := semver.ParseRange(c.rng)
		if err != nil {
			t.Fatalf("ParseRange(%q): %v", c.rng, err)
		}
		v, err := semver.Parse(c.version)
		if err != nil {
			t.Fatalf("Parse(%q): %v", c.version, err)
		}
		if got := r.Match(v); got != c.want {
			t.Errorf("%q matches %s = %v, want %v", c.rng, c.version, got, c.want)
		}
	}
}

func TestRangeRejectsWhatIsNotARange(t *testing.T) {
	for _, s := range []string{"latest", "foo", "1.2.3.4", "next-1", "1.a"} {
		if _, err := semver.ParseRange(s); err == nil {
			t.Errorf("ParseRange(%q) gave no error", s)
		}
	}
}

func TestPrereleaseOrder(t *testing.T) {
	order := []string{"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0"}
	for i := 1; i < len(order); i++ {
		a, _ := semver.Parse(order[i-1])
		b, _ := semver.Parse(order[i])
		if semver.Compare(a, b) >= 0 {
			t.Errorf("%s should sort before %s", order[i-1], order[i])
		}
	}
}
