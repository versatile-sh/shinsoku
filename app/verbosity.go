package app

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/versatile-sh/shinsoku/core/envpat"
	"github.com/versatile-sh/shinsoku/port"
)

const (
	verbosityInfo  = 1
	verbosityDebug = 2
	verbosityTrace = 3
)

func verbosityOf(args []string) ([]string, int, error) {
	out := make([]string, 0, len(args))
	level := 0
	valued := valueFlags()
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return append(out, args[i:]...), level, nil
		}
		switch {
		case valued[a] && i+1 < len(args):
			out = append(out, a, args[i+1])
			i++
		case a == "-v" || a == "-vv" || a == "-vvv":
			level = max(level, len(a)-1)
		case a == "--verbosity":
			if i+1 == len(args) {
				return nil, 0, badUsage("--verbosity needs a level: 1, 2 or 3")
			}
			i++
			n, err := verbosityLevel(args[i])
			if err != nil {
				return nil, 0, err
			}
			level = max(level, n)
		case strings.HasPrefix(a, "--verbosity="):
			n, err := verbosityLevel(strings.TrimPrefix(a, "--verbosity="))
			if err != nil {
				return nil, 0, err
			}
			level = max(level, n)
		default:
			out = append(out, a)
		}
	}
	return out, level, nil
}

func valueFlags() map[string]bool {
	valued := map[string]bool{}
	for _, c := range commands {
		for _, o := range c.options {
			if !strings.HasPrefix(o.arg, "<") {
				continue
			}
			for _, n := range o.names {
				valued["-"+n], valued["--"+n] = true, true
			}
		}
	}
	return valued
}

func verbosityLevel(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > verbosityTrace {
		return 0, badUsage(fmt.Sprintf("--verbosity %q is not 0, 1, 2 or 3", s))
	}
	return n, nil
}

func (env Env) logf(stderr io.Writer, level int, format string, args ...any) {
	if env.Verbosity < level {
		return
	}
	name := [...]string{"", "info", "debug", "trace"}[level]
	fmt.Fprintf(stderr, "shinsoku: %s: %s\n", name, fmt.Sprintf(format, args...))
}

func (env Env) logPlan(stderr io.Writer, g port.Gate, mode string) {
	if env.Verbosity < verbosityInfo {
		return
	}
	env.logf(stderr, verbosityInfo, "%d tasks selected, env mode %s", len(g.Steps), mode)
	for _, s := range g.Steps {
		env.logf(stderr, verbosityDebug, "task %s: needs [%s], declares env [%s], passes through [%s]", s.ID,
			strings.Join(s.Needs, " "), strings.Join(s.Declared, " "), strings.Join(s.PassThrough, " "))
		if env.Verbosity >= verbosityTrace {
			var names []string
			for _, kv := range envpat.Declared(env.Environ, s.Declared) {
				name, _, _ := strings.Cut(kv, "=")
				names = append(names, name)
			}
			env.logf(stderr, verbosityTrace, "task %s: inherited variables the key hashes: [%s]", s.ID, strings.Join(names, " "))
		}
	}
}
