package golist

import (
	"context"
	"slices"
	"strings"
)

var boolBuildFlags = []string{"race", "msan", "asan"}

var valueBuildFlags = []string{"tags", "mod", "modfile", "overlay"}

// BuildFlags returns the flags of a go test flag string that change which files compile.
func BuildFlags(flags string) []string {
	var out []string
	fields := strings.Fields(flags)
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		name, _, hasValue := strings.Cut(strings.TrimLeft(f, "-"), "=")
		switch {
		case !strings.HasPrefix(f, "-"):
		case slices.Contains(boolBuildFlags, name):
			out = append(out, f)
		case slices.Contains(valueBuildFlags, name) && hasValue:
			out = append(out, f)
		case slices.Contains(valueBuildFlags, name) && i+1 < len(fields):
			out = append(out, f, fields[i+1])
			i++
		}
	}
	return out
}

// WithBuildFlags returns a Runner that adds flags to every go list and go test -list it runs through r.
func WithBuildFlags(r Runner, flags []string) Runner {
	if len(flags) == 0 || r == nil {
		return r
	}
	return listing{inner: r, flags: flags}
}

type listing struct {
	inner Runner
	flags []string
}

func (l listing) Run(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	switch {
	case name != "go" || len(args) == 0:
	case args[0] == "list":
		args = slices.Concat(args[:1], l.flags, args[1:])
	case args[0] == "test" && len(args) > 1 && args[1] == "-list":
		args = slices.Concat(args[:1], l.flags, args[1:])
	}
	return l.inner.Run(ctx, dir, name, args...)
}
