//go:build turbodiff

package app_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var (
	turboOutside    = regexp.MustCompile("x import `([^`]+)` leaves the package")
	turboUndeclared = regexp.MustCompile("x cannot import package `([^`]+)` because it is not a dependency")
	turboDenied     = regexp.MustCompile("x Package `([^`]+)` found with tag listed in denylist for `([^`]+)`")
	turboNotAllowed = regexp.MustCompile("x Package `([^`]+)` found without any tag listed in allowlist for `([^`]+)`")
	turboLocation   = regexp.MustCompile(`,-\[([^\]]+):(\d+):\d+\]`)
)

func turboBoundaries(t *testing.T, dir string) []string {
	t.Helper()
	cmd := turboCommand("boundaries")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1", "NO_COLOR=1")
	out, _ := cmd.CombinedOutput()
	lines := strings.Split(string(out), "\n")
	location := func(i int) string {
		for _, l := range lines[i+1 : min(i+4, len(lines))] {
			if m := turboLocation.FindStringSubmatch(l); m != nil {
				rel, err := filepath.Rel(dir, m[1])
				if err != nil || !filepath.IsAbs(m[1]) {
					rel = m[1]
				}
				return filepath.ToSlash(rel) + ":" + m[2]
			}
		}
		return "?"
	}
	var got []string
	for i, l := range lines {
		switch {
		case turboOutside.MatchString(l):
			got = append(got, "outside-package "+location(i))
		case turboUndeclared.MatchString(l):
			got = append(got, "undeclared-dependency "+location(i)+" "+turboUndeclared.FindStringSubmatch(l)[1])
		case turboDenied.MatchString(l):
			m := turboDenied.FindStringSubmatch(l)
			got = append(got, "tag-denied "+m[2]+" "+m[1])
		case turboNotAllowed.MatchString(l):
			m := turboNotAllowed.FindStringSubmatch(l)
			got = append(got, "tag-not-allowed "+m[2]+" "+m[1])
		}
	}
	if len(got) == 0 {
		t.Fatalf("turbo boundaries reported nothing:\n%s", out)
	}
	slices.Sort(got)
	return got
}

func TestBoundariesReportsTheViolationsTurborepoReports(t *testing.T) {
	dir, extra := boundariesProject(t, nil)
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "fixture")
	want := turboBoundaries(t, dir)
	var got []string
	for _, v := range boundariesJSON(t, cli(t, newEnv(t, dir, extra...), "boundaries", "--json")).Violations {
		switch v.Kind {
		case "outside-package":
			got = append(got, v.Kind+" "+v.File+":"+strconv.Itoa(v.Line))
		case "undeclared-dependency":
			got = append(got, v.Kind+" "+v.File+":"+strconv.Itoa(v.Line)+" "+v.Other)
		default:
			got = append(got, v.Kind+" "+v.Package+" "+v.Other)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("violations\nshinsoku %q\n   turbo %q", got, want)
	}
}
