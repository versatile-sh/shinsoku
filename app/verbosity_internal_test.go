package app

import (
	"slices"
	"testing"
)

func TestVerbosityFlagsAreTakenAnywhereBeforeTheDoubleDash(t *testing.T) {
	cases := []struct {
		args  []string
		rest  []string
		level int
	}{
		{[]string{"run", "build", "-v"}, []string{"run", "build"}, 1},
		{[]string{"-vv", "run"}, []string{"run"}, 2},
		{[]string{"run", "-vvv", "--verbosity=1"}, []string{"run"}, 3},
		{[]string{"run", "--verbosity", "2", "t"}, []string{"run", "t"}, 2},
		{[]string{"run", "t", "--", "-v", "--verbosity=3"}, []string{"run", "t", "--", "-v", "--verbosity=3"}, 0},
	}
	for _, c := range cases {
		rest, level, err := verbosityOf(c.args)
		if err != nil || level != c.level || !slices.Equal(rest, c.rest) {
			t.Errorf("%q: %q %d %v, want %q %d", c.args, rest, level, err, c.rest, c.level)
		}
	}
	for _, bad := range [][]string{{"--verbosity=4"}, {"--verbosity=x"}, {"run", "--verbosity"}} {
		if _, _, err := verbosityOf(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
