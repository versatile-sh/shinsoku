package app

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/core/filter"
	"github.com/versatile-sh/shinsoku/core/plan"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/workspace"
)

// QuerySchema is the version of the JSON that shinsoku query prints; a field is only ever added under one version.
const QuerySchema = 1

var queryCommand = command{
	name: "query", args: "packages|tasks|affected [task...] | <graphql|file.gql>",
	summary: "Answer questions about the workspace: its packages, its tasks, and what a change affects and why.",
	about: "shinsoku query packages lists the workspace packages with their path, dependencies and dependents.\n" +
		"shinsoku query tasks [task...] lists the tasks with their package, needs, command, inputs and outputs.\n" +
		"shinsoku query affected [--tasks [task...]] lists the affected packages (or their tasks), each with every reason:\n" +
		"the changed file, the global file, the lockfile, or the chain of dependency edges to a changed package.\n" +
		"The base and head are those of run --affected. The table is for people; --json prints the stable schema of the README.\n" +
		"shinsoku query '<graphql>' (or a .gql or .graphql file) runs a GraphQL query and prints {\"data\": ...};\n" +
		"shinsoku query --schema prints the schema it answers. shinsoku query --playground serves a page to try queries\n" +
		"on a loopback address until Ctrl-C; nothing is served without it.",
	options: []option{
		{[]string{"json"}, "", "print the stable JSON (schema 1) instead of the table"},
		{[]string{"tasks"}, "", "query affected: list the tasks of the affected packages, or only the named tasks"},
		{[]string{"exit-code"}, "", "query affected: exit 1 when anything is affected, 0 when nothing is"},
		{[]string{"affected"}, "", "query packages and tasks: keep only the affected ones, with their reasons"},
		{[]string{"base"}, "<ref>", "the ref to compare with (default SHINSOKU_SCM_BASE or TURBO_SCM_BASE, else main, then origin/main)"},
		{[]string{"head"}, "<ref>", "the ref to compare to, committed changes only (default SHINSOKU_SCM_HEAD or TURBO_SCM_HEAD, else the working tree)"},
		{[]string{"schema"}, "", "print the GraphQL schema the query answers, in SDL; takes no query"},
		{[]string{"variables"}, "<file|json>", "the variables of a GraphQL query: a JSON object, or a file that holds one"},
		{[]string{"playground"}, "", "serve a page to run GraphQL queries in a browser, on --addr, until Ctrl-C"},
		{[]string{"addr"}, "<host:port>", "query --playground: a loopback address to listen on (default 127.0.0.1 on a free port)"},
		filterOption,
		gateOption,
		cwdOption,
	},
}

type queryPackage struct {
	Name         string          `json:"name"`
	Path         string          `json:"path"`
	Dependencies []string        `json:"dependencies"`
	Dependents   []string        `json:"dependents"`
	Reasons      []filter.Reason `json:"reasons,omitempty"`
}

type queryTask struct {
	ID         string          `json:"id"`
	Package    string          `json:"package,omitempty"`
	Needs      []string        `json:"needs"`
	Dir        string          `json:"dir,omitempty"`
	Run        []string        `json:"run"`
	Inputs     []string        `json:"inputs"`
	Outputs    []string        `json:"outputs"`
	Cache      bool            `json:"cache"`
	Persistent bool            `json:"persistent"`
	Tags       []string        `json:"tags,omitempty"`
	About      string          `json:"description,omitempty"`
	Reasons    []filter.Reason `json:"reasons,omitempty"`
}

type queryDoc struct {
	Schema   int            `json:"schema"`
	Query    string         `json:"query"`
	Base     string         `json:"base,omitempty"`
	Head     string         `json:"head,omitempty"`
	Affected *bool          `json:"affected,omitempty"`
	Packages []queryPackage `json:"-"`
	Tasks    []queryTask    `json:"-"`
	Notes    []string       `json:"notes"`
}

type queryDocJSON struct {
	Schema   int             `json:"schema"`
	Query    string          `json:"query"`
	Base     string          `json:"base,omitempty"`
	Head     string          `json:"head,omitempty"`
	Affected *bool           `json:"affected,omitempty"`
	Packages *[]queryPackage `json:"packages,omitempty"`
	Tasks    *[]queryTask    `json:"tasks,omitempty"`
	Notes    []string        `json:"notes"`
}

func (d queryDoc) MarshalJSON() ([]byte, error) {
	out := queryDocJSON{Schema: d.Schema, Query: d.Query, Base: d.Base, Head: d.Head, Affected: d.Affected, Notes: d.Notes}
	if d.Tasks != nil {
		out.Tasks = &d.Tasks
	} else {
		packages := orEmptySlice(d.Packages)
		out.Packages = &packages
	}
	return json.Marshal(out)
}

func orEmptySlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

type queryFlags struct {
	asJSON, tasks, exitCode, affected bool
	filters                           []string
	gate                              string
	names                             []string
}

func queryCmd(ctx context.Context, env Env, args []string, stdout, stderr io.Writer) error {
	fs := flagSet(queryCommand)
	var f queryFlags
	fs.BoolVar(&f.asJSON, "json", false, "")
	fs.BoolVar(&f.tasks, "tasks", false, "")
	fs.BoolVar(&f.exitCode, "exit-code", false, "")
	fs.BoolVar(&f.affected, "affected", false, "")
	filterFlag(fs, &f.filters)
	fs.StringVar(&f.gate, "gate", "", "")
	base := fs.String("base", "", "")
	head := fs.String("head", "", "")
	cwd := fs.String("cwd", "", "")
	schema := fs.Bool("schema", false, "")
	variables := fs.String("variables", "", "")
	playground := fs.Bool("playground", false, "")
	addr := fs.String("addr", "", "")
	positional, err := parseArgs(queryCommand, fs, args)
	if err != nil {
		return err
	}
	if *playground || *addr != "" {
		return queryPlayground(ctx, env, fs, positional, *cwd, f.gate, *addr, *playground, stdout)
	}
	if *schema || *variables != "" || len(positional) > 0 && graphQLArg(positional[0]) {
		set := map[string]bool{}
		fs.Visit(func(fl *flag.Flag) { set[fl.Name] = true })
		return graphQLCmd(ctx, env, graphQLRequest{positional: positional, schema: *schema, variables: *variables, cwd: *cwd, gate: f.gate, set: set}, stdout, stderr)
	}
	if len(positional) == 0 {
		return badUsage("query needs what to ask: packages, tasks, affected or a GraphQL query; --playground serves a page to try queries (see shinsoku query --help)")
	}
	what := positional[0]
	f.names = positional[1:]
	if env, err = env.at(*cwd); err != nil {
		return err
	}
	switch what {
	case "packages", "ls":
		if len(f.names) > 0 || f.tasks || f.exitCode {
			return badUsage("query packages takes --filter, --affected and --json, and no task names")
		}
	case "tasks":
		if f.tasks || f.exitCode {
			return badUsage("query tasks takes task names, --filter, --affected and --json")
		}
	case "affected":
		if f.affected {
			return badUsage("query affected is affected already (fix: drop --affected)")
		}
		if len(f.names) > 0 && !f.tasks {
			return badUsage("query affected takes task names only with --tasks (fix: shinsoku query affected --tasks " + strings.Join(f.names, " ") + ")")
		}
		f.affected = true
		if f.tasks {
			what = "affected-tasks"
		}
	default:
		return badUsage(fmt.Sprintf("query %q: ask for packages, tasks or affected, or give a GraphQL query starting with { or query, or a .gql file", what))
	}
	for name, ref := range map[string]string{"BASE": *base, "HEAD": *head} {
		if ref == "" {
			continue
		}
		if !f.affected {
			return badUsage("--" + strings.ToLower(name) + " needs query affected or --affected")
		}
		env.Environ = append(slices.Clip(env.Environ), "SHINSOKU_SCM_"+name+"="+ref)
	}
	doc, err := runQuery(ctx, env, what, f, stderr)
	if err != nil {
		return err
	}
	if f.asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		err = enc.Encode(doc)
	} else {
		printQuery(stdout, doc)
	}
	if err == nil && f.exitCode && (len(doc.Packages) > 0 || len(doc.Tasks) > 0) {
		return errFailed
	}
	return err
}

func runQuery(ctx context.Context, env Env, what string, f queryFlags, stderr io.Writer) (queryDoc, error) {
	cfg, err := loadConfig(env)
	if err != nil {
		return queryDoc{}, err
	}
	g, err := pickGate(cfg, f.gate)
	if err != nil {
		return queryDoc{}, err
	}
	doc := queryDoc{Schema: QuerySchema, Query: strings.TrimSuffix(what, "-tasks"), Notes: []string{}}
	if what == "ls" {
		doc.Query = "packages"
	}
	var (
		w     port.Workspace
		set   map[string]bool
		aff   affectedSet
		hasWS bool
	)
	picked, err := queryPickTasks(ctx, env, g, f.filters, stderr)
	if err != nil {
		return queryDoc{}, err
	}
	if picked != nil {
		f.filters = nil
	}
	if what != "tasks" || f.affected || len(f.filters) > 0 {
		if w, hasWS, err = env.Registry.Workspace.Workspace(env.Dir); err != nil {
			return queryDoc{}, err
		}
		if !hasWS {
			return queryDoc{}, badUsage(fmt.Sprintf("query %s reads workspace packages and %s holds no JS workspace (fix: run from the workspace root, or use query tasks without --filter and --affected)", doc.Query, env.Dir))
		}
		set, aff, err = queryPackageSet(ctx, env, g, w, f, &doc)
		if err != nil {
			return queryDoc{}, err
		}
		if f.affected && g.Future.AffectedUsingTaskInputs && !aff.shallow {
			if picked, set, err = byTaskInputs(ctx, env, g, aff, picked, set); err != nil {
				return queryDoc{}, err
			}
		}
		if picked != nil && what != "tasks" && what != "affected-tasks" {
			set = ownersOf(g, picked, set)
		}
	}
	for _, n := range doc.Notes {
		fmt.Fprintln(stderr, "shinsoku: "+n)
	}
	if f.affected {
		hit := len(set) > 0
		doc.Affected = &hit
		doc.Base, doc.Head = aff.base, aff.head
	}
	switch what {
	case "packages", "ls", "affected":
		doc.Packages = []queryPackage{}
		for _, p := range w.Packages {
			if set != nil && !set[p.Name] {
				continue
			}
			doc.Packages = append(doc.Packages, queryPackage{
				Name: p.Name, Path: p.Dir, Dependencies: orEmpty(workspace.Closure(w, p.Name)), Dependents: orEmpty(workspace.Dependents(w, p.Name)),
				Reasons: aff.reasons[p.Name],
			})
		}
		return doc, nil
	}
	doc.Tasks, err = queryTasks(g, cfg, f.names, set, picked, aff)
	if hit := len(doc.Tasks) > 0; doc.Affected != nil {
		doc.Affected = &hit
	}
	return doc, err
}

func queryPackageSet(ctx context.Context, env Env, g port.Gate, w port.Workspace, f queryFlags, doc *queryDoc) (map[string]bool, affectedSet, error) {
	sels, err := packageSelectors(f.filters)
	if err != nil {
		return nil, affectedSet{}, err
	}
	always := alwaysFiles(env, g)
	changes := repoChanges(ctx, env)
	set := map[string]bool{}
	for _, p := range w.Packages {
		set[p.Name] = true
	}
	if len(sels) > 0 {
		names, notes, err := filter.Select(w, always, sels, changes, lockedPackages(ctx, env, w))
		if err != nil {
			return nil, affectedSet{}, filterError(err)
		}
		doc.Notes = append(doc.Notes, notes...)
		set = map[string]bool{}
		for _, n := range names {
			set[n] = true
		}
	}
	if !f.affected {
		return set, affectedSet{}, nil
	}
	aff, err := affectedIn(ctx, w, always, env, changes, true, g.Future)
	if err != nil {
		return nil, affectedSet{}, filterError(err)
	}
	doc.Notes = append(doc.Notes, aff.notes...)
	for n := range set {
		if _, ok := aff.reasons[n]; !ok {
			delete(set, n)
		}
	}
	return set, aff, nil
}

func byTaskInputs(ctx context.Context, env Env, g port.Gate, aff affectedSet, picked, set map[string]bool) (map[string]bool, map[string]bool, error) {
	why, err := touchedTasks(ctx, env, g, aff.files, aff.locked)
	if err != nil {
		return nil, nil, err
	}
	tasks, packages := map[string]bool{}, map[string]bool{}
	for _, s := range g.Steps {
		if why[s.ID] == "" || picked != nil && !picked[s.ID] {
			continue
		}
		tasks[s.ID] = true
		if s.Package != "" && (set == nil || set[s.Package]) {
			packages[s.Package] = true
		}
	}
	return tasks, packages, nil
}

func queryPickTasks(ctx context.Context, env Env, g port.Gate, raw []string, stderr io.Writer) (map[string]bool, error) {
	sels, err := parseSelectors(raw)
	if err != nil || !taskLevel(sels) && !(g.Future.FilterUsingTasks && len(sels) > 0) {
		return nil, err
	}
	ids, err := selectTasks(ctx, env, g, sels, stderr)
	if err != nil {
		return nil, err
	}
	picked := map[string]bool{}
	for _, id := range ids {
		picked[id] = true
	}
	return picked, nil
}

func ownersOf(g port.Gate, picked, within map[string]bool) map[string]bool {
	out := map[string]bool{}
	for _, s := range g.Steps {
		if picked[s.ID] && s.Package != "" && within[s.Package] {
			out[s.Package] = true
		}
	}
	return out
}

func queryTasks(g port.Gate, cfg port.Config, names []string, set, picked map[string]bool, aff affectedSet) ([]queryTask, error) {
	keep := map[string]bool{}
	for _, t := range names {
		if err := knownTask(g, cfg, t); err != nil {
			return nil, err
		}
		for _, id := range plan.Named(g, t) {
			keep[id] = true
		}
	}
	out := []queryTask{}
	for _, s := range g.Steps {
		if len(names) > 0 && !keep[s.ID] {
			continue
		}
		if set != nil && !set[s.Package] || picked != nil && !picked[s.ID] {
			continue
		}
		inputs, err := plan.AffectInputs(s)
		if err != nil {
			return nil, fmt.Errorf("task %s: %w", s.ID, err)
		}
		out = append(out, queryTask{
			ID: s.ID, Package: s.Package, Needs: orEmpty(s.Needs), Dir: s.Dir, Run: orEmpty(s.Run),
			Inputs: orEmpty(inputs), Outputs: orEmpty(s.Outputs), Cache: !s.NoCache && !s.Persistent, Persistent: s.Persistent,
			Tags: s.Tags, About: s.Description, Reasons: aff.reasons[s.Package],
		})
	}
	return out, nil
}

func printQuery(w io.Writer, doc queryDoc) {
	switch {
	case doc.Tasks != nil:
		printQueryTasks(w, doc)
	default:
		printQueryPackages(w, doc)
	}
}

func affectedHeader(doc queryDoc, n int, noun string) string {
	if doc.Affected == nil {
		return plural(n, noun)
	}
	to := "the working tree"
	if doc.Head != "" {
		to = doc.Head
	}
	return fmt.Sprintf("%s affected, from %s to %s", plural(n, noun), doc.Base, to)
}

func printQueryPackages(w io.Writer, doc queryDoc) {
	fmt.Fprintln(w, affectedHeader(doc, len(doc.Packages), "package"))
	rows := [][]string{}
	for _, p := range doc.Packages {
		if doc.Affected == nil {
			rows = append(rows, []string{p.Name, p.Path, strings.Join(p.Dependencies, ",")})
			continue
		}
		for i, r := range p.Reasons {
			name, path := p.Name, p.Path
			if i > 0 {
				name, path = "", ""
			}
			rows = append(rows, []string{name, path, reasonText(r)})
		}
	}
	head := []string{"PACKAGE", "PATH", "DEPENDS ON"}
	if doc.Affected != nil {
		head[2] = "REASON"
	}
	table(w, head, rows)
}

func printQueryTasks(w io.Writer, doc queryDoc) {
	fmt.Fprintln(w, affectedHeader(doc, len(doc.Tasks), "task"))
	rows := [][]string{}
	for _, t := range doc.Tasks {
		if doc.Affected == nil {
			rows = append(rows, []string{t.ID, t.Package, strings.Join(t.Needs, ","), strings.Join(t.Inputs, ","), t.About})
			continue
		}
		for i, r := range t.Reasons {
			id, pkg := t.ID, t.Package
			if i > 0 {
				id, pkg = "", ""
			}
			rows = append(rows, []string{id, pkg, reasonText(r)})
		}
	}
	head := []string{"TASK", "PACKAGE", "NEEDS", "INPUTS", "DESCRIPTION"}
	if !slices.ContainsFunc(doc.Tasks, func(t queryTask) bool { return t.About != "" }) {
		head = head[:4]
		for i := range rows {
			rows[i] = rows[i][:min(len(rows[i]), 4)]
		}
	}
	if doc.Affected != nil {
		head = []string{"TASK", "PACKAGE", "REASON"}
	}
	table(w, head, rows)
}

func reasonText(r filter.Reason) string {
	switch r.Kind {
	case filter.ReasonGlobal:
		return "global file " + r.File + " changed"
	case filter.ReasonFile:
		return "changed " + r.File
	case filter.ReasonLockfile, filter.ReasonShallow:
		return r.Detail
	case filter.ReasonDependency:
		return "depends on changed " + r.Package + " (" + strings.Join(r.Path, " -> ") + ")"
	}
	return r.Kind
}

func table(w io.Writer, head []string, rows [][]string) {
	if len(rows) == 0 {
		return
	}
	width := make([]int, len(head))
	for _, r := range append([][]string{head}, rows...) {
		for i, c := range r {
			width[i] = max(width[i], len(c))
		}
	}
	for _, r := range append([][]string{head}, rows...) {
		var b strings.Builder
		for i, c := range r {
			if i == len(r)-1 {
				b.WriteString(c)
				break
			}
			fmt.Fprintf(&b, "%-*s  ", width[i], c)
		}
		fmt.Fprintln(w, "  "+strings.TrimRight(b.String(), " "))
	}
}
