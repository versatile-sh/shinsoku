package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/workspace"
)

type taskJSON struct {
	ID       string   `json:"id"`
	Run      []string `json:"run"`
	Dir      string   `json:"dir,omitempty"`
	Needs    []string `json:"needs,omitempty"`
	Packages []string `json:"packages,omitempty"`
	Listing  string   `json:"listing_error,omitempty"`
	Affected string   `json:"affected,omitempty"`
	About    string   `json:"description,omitempty"`
}

func lsCmd(ctx context.Context, env Env, args []string, stdout, stderr io.Writer) error {
	c, _ := findCommand("ls")
	fs := flagSet(c)
	withPackages := fs.Bool("packages", false, "")
	asJSON := fs.Bool("json", false, "")
	output := fs.String("output", "pretty", "")
	name := fs.String("gate", "", "")
	cwd := fs.String("cwd", "", "")
	var filters []string
	filterFlag(fs, &filters)
	affected := fs.Bool("affected", false, "")
	positional, err := parseArgs(c, fs, args)
	if err != nil {
		return err
	}
	switch *output {
	case "json":
		*asJSON = true
	case "pretty":
	default:
		return badUsage(fmt.Sprintf("--output=%s is not pretty or json", *output))
	}
	if len(positional) > 0 && (len(filters) > 0 || *affected) {
		return badUsage("ls takes package names or --filter/--affected, not both (fix: name the packages in --filter)")
	}
	if env, err = env.at(*cwd); err != nil {
		return err
	}
	cfg, err := loadConfig(env)
	if err != nil {
		return err
	}
	g, err := pickGate(cfg, *name)
	if err != nil {
		return err
	}
	if len(positional) > 0 {
		return lsPackages(env, g, positional, *asJSON, stdout)
	}
	var chosen selection
	var keep map[string]bool
	if len(filters) > 0 || *affected {
		ids, sel, err := filteredTasks(ctx, env, g, filters, *affected, stderr)
		if err != nil {
			return err
		}
		chosen, keep = sel, map[string]bool{}
		for _, id := range ids {
			keep[id] = true
		}
	}
	tasks := make([]taskJSON, 0, len(g.Steps))
	for _, s := range g.Steps {
		if keep != nil && !keep[s.ID] {
			continue
		}
		t := taskJSON{ID: s.ID, Run: s.Run, Dir: s.Dir, Needs: s.Needs, Affected: chosen.reason(s), About: s.Description}
		if l, ok := env.lister(s); ok && *withPackages {
			if t.Packages, err = l.Packages(ctx, s, env.Dir, nil); err != nil {
				t.Listing = err.Error()
			}
		}
		tasks = append(tasks, t)
	}
	ws, err := listWorkspace(env)
	if err != nil {
		return err
	}
	if chosen.set != nil && ws != nil {
		ws.Packages = slices.DeleteFunc(ws.Packages, func(p packageJSON) bool { return !chosen.set[p.Name] })
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		doc := map[string]any{"gate": g.Name, "tasks": tasks}
		if ws != nil {
			doc["workspace"] = ws
		}
		return enc.Encode(doc)
	}
	defer printWorkspace(stdout, ws)
	width := 0
	for _, t := range tasks {
		width = max(width, len(t.ID))
	}
	fmt.Fprintf(stdout, "%s: %s\n", g.Name, plural(len(tasks), "task"))
	for _, t := range tasks {
		var about []string
		if len(t.Needs) > 0 {
			about = append(about, "needs "+strings.Join(t.Needs, ","))
		}
		if t.Dir != "" {
			about = append(about, "dir "+t.Dir)
		}
		if t.Affected != "" {
			about = append(about, "affected: "+t.Affected)
		}
		about = append(about, "run "+strings.Join(t.Run, "; "))
		if t.About != "" {
			about = append(about, "# "+t.About)
		}
		fmt.Fprintf(stdout, "  %-*s  %s\n", width, t.ID, strings.Join(about, "  "))
		if !*withPackages {
			continue
		}
		switch {
		case t.Listing != "":
			fmt.Fprintf(stdout, "  %-*s  packages: cannot list: %s\n", width, "", t.Listing)
		case goOf(g, t.ID) == nil:
			fmt.Fprintf(stdout, "  %-*s  packages: none\n", width, "")
		default:
			fmt.Fprintf(stdout, "  %-*s  %s: %s\n", width, "", plural(len(t.Packages), "package"), strings.Join(t.Packages, " "))
		}
	}
	return nil
}

func goOf(g port.Gate, id string) *port.GoTask {
	for _, s := range g.Steps {
		if s.ID == id {
			return s.Go
		}
	}
	return nil
}

type packageJSON struct {
	Name         string   `json:"name"`
	Path         string   `json:"path"`
	Scripts      []string `json:"scripts"`
	Needs        []string `json:"needs"`
	Dependencies []string `json:"dependencies"`
	Dependents   []string `json:"dependents"`
}

type workspaceJSON struct {
	Manager  string        `json:"packageManager"`
	Packages []packageJSON `json:"packages"`
}

func listWorkspace(env Env) (*workspaceJSON, error) {
	w, ok, err := env.Registry.Workspace.Workspace(env.Dir)
	if err != nil || !ok {
		return nil, err
	}
	out := &workspaceJSON{Manager: w.Manager, Packages: []packageJSON{}}
	for _, p := range w.Packages {
		out.Packages = append(out.Packages, packageJSON{
			Name: p.Name, Path: p.Dir, Scripts: orEmpty(slices.Sorted(maps.Keys(p.Scripts))), Needs: orEmpty(p.Deps),
			Dependencies: orEmpty(workspace.Closure(w, p.Name)), Dependents: orEmpty(workspace.Dependents(w, p.Name)),
		})
	}
	return out, nil
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func printWorkspace(w io.Writer, ws *workspaceJSON) {
	if ws == nil {
		return
	}
	fmt.Fprintf(w, "workspace: %s, %s\n", ws.Manager, plural(len(ws.Packages), "package"))
	width, dirs := 0, 0
	for _, p := range ws.Packages {
		width, dirs = max(width, len(p.Name)), max(dirs, len(p.Path))
	}
	for _, p := range ws.Packages {
		line := fmt.Sprintf("  %-*s  %-*s", width, p.Name, dirs, p.Path)
		if len(p.Needs) > 0 {
			line += "  needs " + strings.Join(p.Needs, ",")
		}
		fmt.Fprintln(w, strings.TrimRight(line, " "))
	}
}

type packageTaskJSON struct {
	Name  string   `json:"name"`
	ID    string   `json:"id"`
	Run   []string `json:"run"`
	About string   `json:"description,omitempty"`
}

type packageDetailJSON struct {
	Name         string            `json:"name"`
	Path         string            `json:"path"`
	Dependencies []string          `json:"dependencies"`
	Dependents   []string          `json:"dependents"`
	Tasks        []packageTaskJSON `json:"tasks"`
}

func lsPackages(env Env, g port.Gate, names []string, asJSON bool, stdout io.Writer) error {
	ws, err := listWorkspace(env)
	if err != nil {
		return err
	}
	if ws == nil {
		return badUsage("ls <package> lists packages of a JS workspace, and " + env.Dir + " holds none (fix: run ls without arguments)")
	}
	byName := map[string]packageJSON{}
	for _, p := range ws.Packages {
		byName[p.Name] = p
	}
	out := make([]packageDetailJSON, 0, len(names))
	for _, n := range names {
		p, ok := byName[n]
		if !ok {
			return badUsage(fmt.Sprintf("no workspace package is named %q (fix: use the name field of a package.json; shinsoku ls lists them)", n))
		}
		d := packageDetailJSON{Name: p.Name, Path: p.Path, Dependencies: p.Needs, Dependents: p.Dependents, Tasks: []packageTaskJSON{}}
		for _, s := range g.Steps {
			if s.Package == p.Name {
				d.Tasks = append(d.Tasks, packageTaskJSON{Name: strings.TrimPrefix(s.ID, p.Name+"#"), ID: s.ID, Run: s.Run, About: s.Description})
			}
		}
		out = append(out, d)
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{"gate": g.Name, "packageManager": ws.Manager, "packages": out})
	}
	for i, d := range out {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		fmt.Fprintf(stdout, "%s\n  path          %s\n  dependencies  %s\n  dependents    %s\n  %s\n", d.Name, d.Path, listOrNone(d.Dependencies), listOrNone(d.Dependents), plural(len(d.Tasks), "task"))
		width := 0
		for _, t := range d.Tasks {
			width = max(width, len(t.Name))
		}
		for _, t := range d.Tasks {
			line := "run " + strings.Join(t.Run, "; ")
			if t.About != "" {
				line += "  # " + t.About
			}
			fmt.Fprintf(stdout, "    %-*s  %s\n", width, t.Name, line)
		}
	}
	return nil
}

func listOrNone(s []string) string {
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, ", ")
}
