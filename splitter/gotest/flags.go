package gotest

import (
	"fmt"
	"slices"
	"strings"
)

type safeFlag struct {
	value bool
	why   string
	check func(value string) string
}

var safeFlags = map[string]safeFlag{
	"count":                {value: true, why: "repeats each test inside its own package binary, whichever command line names the package"},
	"race":                 {why: "a build mode applied to every package the command builds, the same in each shard"},
	"msan":                 {why: "a build mode applied to every package the command builds, the same in each shard"},
	"asan":                 {why: "a build mode applied to every package the command builds, the same in each shard"},
	"short":                {why: "read by each test inside its own binary"},
	"v":                    {why: "changes only how much a package binary prints"},
	"x":                    {why: "prints the build commands; changes no result"},
	"work":                 {why: "keeps the build directory; changes no result"},
	"a":                    {why: "rebuilds every package; the binaries are the same"},
	"fullpath":             {why: "changes only how file names are printed"},
	"p":                    {value: true, why: "how many packages build and run at once; packages never share a process"},
	"parallel":             {value: true, why: "a limit inside one package binary, whichever command line names the package"},
	"shuffle":              {value: true, why: "orders the tests inside one package binary; a cut package already requires independent tests"},
	"cpu":                  {value: true, why: "a GOMAXPROCS list each package binary applies to its own tests"},
	"timeout":              {value: true, why: "bounds one package binary, which runs whole in one shard unless cut, and the plan says so when it is"},
	"tags":                 {value: true, why: "build constraints for every package, passed to the listing too"},
	"vet":                  {value: true, why: "the vet checks run on each tested package before its binary"},
	"mod":                  {value: true, why: "the module mode of the whole build, passed to the listing too"},
	"modfile":              {value: true, why: "the go.mod of the whole build, passed to the listing too"},
	"modcacherw":           {why: "the permissions of the module cache; changes no result"},
	"overlay":              {value: true, why: "replaces files for the whole build, passed to the listing too"},
	"trimpath":             {why: "rewrites file paths in every binary the same way"},
	"buildvcs":             {why: "stamps version control data into main binaries; a test binary is the same in each shard"},
	"cover":                {why: "instruments each tested package in its own binary"},
	"covermode":            {value: true, why: "the counter mode of every instrumented package"},
	"coverpkg":             {value: true, why: "a package list each test binary instruments, independent of which packages the command names"},
	"ldflags":              {value: true, why: "applies at the link of each test binary, and each test binary's package is named in its shard"},
	"gcflags":              {value: true, why: "with all= it applies to every package of every binary", check: allPattern},
	"asmflags":             {value: true, why: "with all= it applies to every package of every binary", check: allPattern},
	"benchmem":             {why: "has an effect only with -bench, which a split refuses"},
	"benchtime":            {value: true, why: "has an effect only with -bench, which a split refuses"},
	"blockprofilerate":     {value: true, why: "a sampling rate each package binary sets for itself"},
	"memprofilerate":       {value: true, why: "a sampling rate each package binary sets for itself"},
	"mutexprofilefraction": {value: true, why: "a sampling rate each package binary sets for itself"},
}

func allPattern(value string) string {
	if strings.HasPrefix(value, "all=") {
		return ""
	}
	return "without all= it applies only to the packages named on the command line, and a package one shard names is only a dependency in another"
}

var reservedFlags = []string{"run", "skip", "json", "list"}

var refusedFlags = map[string]string{
	"bench":               "each bucket of a split package would run every benchmark again",
	"fuzz":                "fuzzing runs one target for a duration, which no shard can share",
	"fuzztime":            "it belongs to -fuzz, which no shard can share",
	"fuzzminimizetime":    "it belongs to -fuzz, which no shard can share",
	"failfast":            "it stops a package at its first failure, so the shards and the unsplit run would test different sets",
	"args":                "every argument after it goes to the test binary, so the packages shinsoku adds to each shard would not be tested",
	"c":                   "it compiles the test binaries without running them, so no shard runs a test",
	"n":                   "it prints the commands without running them, so no shard runs a test",
	"exec":                "it runs each test binary through another program, which shinsoku cannot prove behaves the same per shard",
	"toolexec":            "it runs each build tool through another program, which shinsoku cannot prove behaves the same per shard",
	"C":                   "it changes the directory the command runs in, away from the one shinsoku lists",
	"buildmode":           "it changes what is built, which shinsoku cannot prove is the same per shard",
	"compiler":            "shinsoku lists and checks packages with the gc toolchain only",
	"gccgoflags":          "shinsoku lists and checks packages with the gc toolchain only",
	"installsuffix":       "it changes where packages are installed, which shinsoku cannot prove is the same per shard",
	"linkshared":          "it links against shared libraries, which shinsoku cannot prove are the same per shard",
	"pkgdir":              "it changes where packages are installed, which shinsoku cannot prove is the same per shard",
	"pgo":                 "the profile picked for each main package depends on the packages named, which shinsoku cannot prove is the same per shard",
	"artifacts":           "every shard would write into the same output directory",
	"debug-actiongraph":   oneFile,
	"debug-trace":         oneFile,
	"debug-runtime-trace": oneFile,
}

var outputFlags = []string{"coverprofile", "cpuprofile", "memprofile", "blockprofile", "mutexprofile", "trace", "outputdir", "o"}

const oneFile = "every shard would write the same file, so the last one to end wins"

const unknownFix = "run this step unsplit, or ask for the flag to be supported"

func isShellMeta(field string) bool {
	return strings.ContainsAny(field, "$`'\"\\;|&<>()*?[]{}!") || strings.HasPrefix(field, "~") || strings.HasPrefix(field, "#")
}

func flagName(f string) (name, value string, hasValue bool) {
	body, ok := strings.CutPrefix(f, "--")
	if !ok {
		body = strings.TrimPrefix(f, "-")
	}
	name, value, hasValue = strings.Cut(body, "=")
	return strings.TrimPrefix(name, "test."), value, hasValue
}

func isFlag(f string) bool {
	return strings.HasPrefix(f, "-") && f != "-" && f != "--" && !strings.HasPrefix(f, "---")
}

func refuseFlag(id, where, f string) error {
	name, _, _ := flagName(f)
	switch {
	case slices.Contains(reservedFlags, name):
		return invalid(id, fmt.Sprintf("has the flag %s in %s, which shinsoku sets on each shard", f, where), "remove it")
	case slices.Contains(outputFlags, name):
		return invalid(id, fmt.Sprintf("has the flag %s in %s, which a split cannot honour: %s", f, where, oneFile), "remove it, or run it in a step without split")
	}
	if why, ok := refusedFlags[name]; ok {
		return invalid(id, fmt.Sprintf("has the flag %s in %s, which a split cannot honour: %s", f, where, why), "remove it, or run it in a step without split")
	}
	if _, ok := safeFlags[name]; !ok {
		return invalid(id, fmt.Sprintf("has the flag %s in %s, which shinsoku does not know to be safe when the package list is divided", f, where), unknownFix)
	}
	return nil
}

type scan struct {
	id, where string
	shell     bool
	countOne  bool
}

func (s *scan) fields(fields []string) error {
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if s.shell && isShellMeta(f) {
			return invalid(s.id, fmt.Sprintf("has %s in %s, which the shell expands or reads after shinsoku checks it", f, s.where), "write the flags literally, without $, backticks, quotes, backslashes or other shell characters; "+unknownFix)
		}
		switch {
		case f == placeholder:
			continue
		case !isFlag(f):
			return invalid(s.id, fmt.Sprintf("has %s in %s, which is not a flag shinsoku knows", f, s.where), "list packages in packages:, not in the flags; "+unknownFix)
		}
		if err := refuseFlag(s.id, s.where, f); err != nil {
			return err
		}
		name, value, hasValue := flagName(f)
		rule := safeFlags[name]
		if rule.value && !hasValue {
			if !s.shell || i+1 >= len(fields) || fields[i+1] == placeholder {
				return invalid(s.id, fmt.Sprintf("has the flag %s in %s without a value", f, s.where), "write it as "+f+"=value")
			}
			i++
			value = fields[i]
			if isShellMeta(value) {
				return invalid(s.id, fmt.Sprintf("has %s in %s, which the shell expands or reads after shinsoku checks it", value, s.where), "write the flags literally, without $, backticks, quotes, backslashes or other shell characters; "+unknownFix)
			}
		}
		if rule.check != nil {
			if why := rule.check(value); why != "" {
				return invalid(s.id, fmt.Sprintf("has the flag %s in %s, which a split cannot honour: %s", f, s.where, why), "write it as -"+name+"=all=..., or run it in a step without split")
			}
		}
		if name == "count" && value == "1" {
			s.countOne = true
		}
	}
	return nil
}

const placeholder = "\x00"

func checkTemplate(id, text string) error {
	const where = "its command"
	fields := strings.Fields(text)
	for _, f := range fields {
		if isShellMeta(f) {
			return invalid(id, fmt.Sprintf("has %s in %s, which the shell expands or reads after shinsoku checks it", f, where), "write the command literally, without $, backticks, quotes, backslashes or other shell characters")
		}
	}
	first := slices.Index(fields, placeholder)
	if first < 0 {
		first = len(fields)
	}
	s := scan{id: id, where: where, shell: true}
	if len(fields) >= 2 && fields[0] == "go" && fields[1] == "test" {
		if err := s.fields(fields[2:first]); err != nil {
			return err
		}
	}
	rest := fields[first:]
	between, after := rest, []string(nil)
	if sep := slices.Index(rest, "--"); sep >= 0 {
		between, after = rest[:sep], rest[sep+1:]
	}
	for _, f := range between {
		if f != placeholder {
			return invalid(id, fmt.Sprintf("has %s in %s after its first placeholder and before --, where shinsoku cannot tell whether it belongs to the program or to go test", f, where), "put the program's own arguments before the first placeholder and go test flags after -- or in flags")
		}
	}
	return s.fields(after)
}

func checkGOFLAGS(id, where, text string) error {
	fields, err := splitQuoted(text)
	if err != nil {
		return invalid(id, fmt.Sprintf("has %s that go cannot parse: %v", where, err), "fix the quoting of GOFLAGS")
	}
	s := scan{id: id, where: where}
	return s.fields(fields)
}

func splitQuoted(s string) ([]string, error) {
	var out []string
	for {
		s = strings.TrimLeft(s, " \t\n\r")
		if s == "" {
			return out, nil
		}
		if q := s[0]; q == '"' || q == '\'' {
			end := strings.IndexByte(s[1:], q)
			if end < 0 {
				return nil, fmt.Errorf("unterminated %c string", q)
			}
			out = append(out, s[1:end+1])
			s = s[end+2:]
			continue
		}
		end := strings.IndexAny(s, " \t\n\r")
		if end < 0 {
			end = len(s)
		}
		out = append(out, s[:end])
		s = s[end:]
	}
}

func checkFlags(id string, o options) error {
	s := scan{id: id, where: "flags", shell: true}
	if err := s.fields(strings.Fields(o.flags)); err != nil {
		return err
	}
	if !s.countOne && !o.allowCached {
		return invalid(id, "has flags without -count=1, so go test may replay cached results and the shards would prove nothing and record zero times", "add -count=1 to flags and to run, or set allow-cached: true to accept cached results")
	}
	return nil
}
