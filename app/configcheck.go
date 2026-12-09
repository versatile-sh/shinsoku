package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/versatile-sh/shinsoku/config/schemadoc"
)

const configCheckVersion = 1

var errConfigInvalid = errors.New("configuration invalid")

var configCommand = command{
	name: "config", args: "check", summary: "Check the configuration file: the full load, with every problem named.",
	about: "shinsoku config check loads shinsoku.yml, shinsoku.json or the turbo.json it would read, exactly as run does: unknown keys,\n" +
		"duplicate ids, unknown needs, cycles, cache and remote settings. It prints each problem with its file, line, key and fix,\n" +
		"and exits 2 when there is one; the notices of a file that loads are printed too.\n" +
		"Editors complete and check the file against the JSON Schema that shinsoku schema prints.",
	options: []option{
		{[]string{"json"}, "", "print JSON: schema, file, ok, gates, tasks, problems (file, line, key, message, fix) and notices; see shinsoku schema config-check"},
		cwdOption,
	},
}

type configProblem struct {
	File    string `json:"file"`
	Line    int    `json:"line,omitempty"`
	Key     string `json:"key,omitempty"`
	Message string `json:"message"`
	Fix     string `json:"fix,omitempty"`
}

type configCheck struct {
	Schema   int             `json:"schema"`
	File     string          `json:"file"`
	OK       bool            `json:"ok"`
	Gates    int             `json:"gates"`
	Tasks    int             `json:"tasks"`
	Problems []configProblem `json:"problems"`
	Notices  []string        `json:"notices"`
}

func configCheckSchema() []byte {
	problem := schemadoc.Object("One thing wrong with the configuration.", map[string]schemadoc.Schema{
		"file":    schemadoc.Str("The configuration file; empty when none was found."),
		"line":    schemadoc.Int("The line of the problem; absent when it is not known.", 1),
		"key":     schemadoc.Str("The key, task, gate or step the problem names."),
		"message": schemadoc.Str("What is wrong."),
		"fix":     schemadoc.Str("How to fix it."),
	}, "file", "message")
	return schemadoc.Marshal(schemadoc.Document("shinsoku config check --json", schemadoc.Object("The result of config check.", map[string]schemadoc.Schema{
		"schema":   schemadoc.Const("The version of this shape.", configCheckVersion),
		"file":     schemadoc.Str("The configuration file that was read; empty when none was found."),
		"ok":       schemadoc.Bool("true when the file loads."),
		"gates":    schemadoc.Int("The gates of the file.", 0),
		"tasks":    schemadoc.Int("The tasks of every gate.", 0),
		"problems": schemadoc.List("The problems; empty when ok.", problem),
		"notices":  schemadoc.Strings("What the load printed without failing."),
	}, "schema", "file", "ok", "gates", "tasks", "problems", "notices")))
}

func configCmd(env Env, args []string, stdout io.Writer) error {
	fs := flagSet(configCommand)
	asJSON := fs.Bool("json", false, "")
	cwd := fs.String("cwd", "", "")
	positional, err := parseArgs(configCommand, fs, args)
	if err != nil {
		return err
	}
	if len(positional) != 1 || positional[0] != "check" {
		return badUsage("config takes check (see shinsoku config --help)")
	}
	if env, err = env.at(*cwd); err != nil {
		return err
	}
	file, data := configSource(env)
	out := configCheck{Schema: configCheckVersion, File: file, Problems: []configProblem{}, Notices: []string{}}
	cfg, err := loadConfig(env)
	if err != nil {
		out.Problems = configProblems(file, data, err)
	} else {
		out.OK, out.Gates = true, len(cfg.Gates)
		for _, g := range cfg.Gates {
			out.Tasks += len(g.Steps)
		}
		out.Notices = append(out.Notices, cfg.Notices...)
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			return err
		}
	} else {
		printConfigCheck(stdout, out)
	}
	if !out.OK {
		return errConfigInvalid
	}
	return nil
}

func printConfigCheck(w io.Writer, c configCheck) {
	name := c.File
	if name == "" {
		name = "configuration"
	}
	if c.OK {
		fmt.Fprintf(w, "%s: ok, %s, %s\n", name, plural(c.Gates, "gate"), plural(c.Tasks, "task"))
	} else {
		fmt.Fprintf(w, "%s: %s\n", name, plural(len(c.Problems), "problem"))
	}
	for _, p := range c.Problems {
		at := name
		if p.Line > 0 {
			at += ":" + strconv.Itoa(p.Line)
		}
		fmt.Fprintf(w, "  %s: %s\n", at, p.Message)
		if p.Fix != "" {
			fmt.Fprintf(w, "    fix: %s\n", p.Fix)
		}
	}
	for _, n := range c.Notices {
		fmt.Fprintf(w, "  notice: %s\n", n)
	}
}

func configSource(env Env) (string, []byte) {
	found := present(env, env.Registry.Formats)
	if len(found) == 0 {
		found = present(env, env.Registry.Fallbacks)
	}
	if len(found) != 1 {
		return "", nil
	}
	data, _ := os.ReadFile(env.file(found[0].File()))
	return found[0].File(), data
}

var (
	segmentStart = regexp.MustCompile(`(?:^|; )line \d+: `)
	lineOf       = regexp.MustCompile(`^line (\d+): `)
	fixOf        = regexp.MustCompile(`\s*\(fix: (.+)\)\s*$`)
	keyOf        = regexp.MustCompile(`(?:unknown key |key |task |gate |step |need |lock |has )"([^"]+)"`)
)

func configProblems(file string, data []byte, err error) []configProblem {
	msg := strings.TrimPrefix(err.Error(), file+": ")
	var parts []string
	starts := segmentStart.FindAllStringIndex(msg, -1)
	for i, s := range starts {
		end := len(msg)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		parts = append(parts, strings.TrimPrefix(msg[s[0]:end], "; "))
	}
	if len(parts) == 0 {
		parts = []string{msg}
	}
	problems := make([]configProblem, 0, len(parts))
	for _, part := range parts {
		p := configProblem{File: file}
		if m := lineOf.FindStringSubmatch(part); m != nil {
			p.Line, _ = strconv.Atoi(m[1])
			part = part[len(m[0]):]
		}
		if m := fixOf.FindStringSubmatch(part); m != nil {
			p.Fix = m[1]
			part = part[:len(part)-len(m[0])]
		}
		p.Message = part
		p.Key = keyIn(part)
		if p.Line == 0 && p.Key != "" {
			p.Line = lineWith(data, p.Key)
		}
		problems = append(problems, p)
	}
	return problems
}

func keyIn(message string) string {
	all := keyOf.FindAllStringSubmatch(message, -1)
	switch {
	case len(all) == 0:
		return ""
	case strings.HasPrefix(message, "unknown key "):
		return all[0][1]
	}
	return all[len(all)-1][1]
}

func lineWith(data []byte, key string) int {
	at := regexp.MustCompile(`(?:^|[\s"'\[:,-])` + regexp.QuoteMeta(key) + `(?:["':\],\s]|$)`)
	for i, line := range strings.Split(string(data), "\n") {
		if at.MatchString(line) {
			return i + 1
		}
	}
	return 0
}
