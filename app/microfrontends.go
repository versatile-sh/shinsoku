package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	iofs "io/fs"
	"maps"
	"net"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/config/jsonfile"
	"github.com/versatile-sh/shinsoku/microfrontends"
	"github.com/versatile-sh/shinsoku/port"
)

var microfrontendsCommand = command{
	name: "microfrontends", args: "",
	summary: "Print the routing table of the microfrontends.json of the workspace.",
	about: "shinsoku run starts the local proxy of microfrontends.json, on options.localProxyPort (default 3024), when it\n" +
		"runs the development task of one of its applications, and stops it when the run ends.",
	options: []option{{[]string{"json"}, "", "print JSON"}, cwdOption},
}

func findMicrofrontends(env Env) (microfrontends.Config, []port.Package, bool, error) {
	w, ok, err := env.Registry.Workspace.Workspace(env.Dir)
	if err != nil || !ok {
		return microfrontends.Config{}, nil, false, err
	}
	root, err := os.OpenRoot(env.Dir)
	if err != nil {
		return microfrontends.Config{}, nil, false, err
	}
	defer root.Close()
	var found []string
	for _, p := range w.Packages {
		for _, name := range microfrontends.Files {
			if _, err := root.Stat(path.Join(p.Dir, name)); err == nil {
				found = append(found, path.Join(p.Dir, name))
			}
		}
	}
	switch len(found) {
	case 0:
		return microfrontends.Config{}, nil, false, nil
	case 1:
	default:
		return microfrontends.Config{}, nil, false, fmt.Errorf("the workspace has %d microfrontends files (%s), and shinsoku reads one (fix: keep one)", len(found), strings.Join(found, ", "))
	}
	data, err := iofs.ReadFile(root.FS(), found[0])
	if err != nil {
		return microfrontends.Config{}, nil, false, err
	}
	if data, err = jsonfile.StripJSONC(data); err != nil {
		return microfrontends.Config{}, nil, false, fmt.Errorf("%s: %w", found[0], err)
	}
	c, err := microfrontends.Parse(found[0], data)
	if err != nil {
		return microfrontends.Config{}, nil, false, err
	}
	names := map[string]bool{}
	for _, p := range w.Packages {
		names[p.Name] = true
	}
	for _, a := range c.Apps {
		if !names[a.Package] {
			return microfrontends.Config{}, nil, false, fmt.Errorf("%s: application %s is the package %s, which is not a workspace package (fix: set packageName, one of %s)", c.File, a.Name, a.Package, strings.Join(slices.Sorted(maps.Keys(names)), ", "))
		}
	}
	return c, w.Packages, true, nil
}

func withMicrofrontends(env Env, g port.Gate, stderr io.Writer) (port.Gate, *microfrontends.Config, error) {
	if !slices.ContainsFunc(g.Steps, func(s port.Step) bool { return s.Persistent && s.Package != "" }) {
		return g, nil, nil
	}
	c, _, ok, err := findMicrofrontends(env)
	if err != nil || !ok {
		return g, nil, err
	}
	steps := slices.Clone(g.Steps)
	served := false
	for i, s := range steps {
		j := slices.IndexFunc(c.Apps, func(a microfrontends.App) bool { return s.Persistent && s.ID == a.Package+"#"+a.Task })
		if j < 0 {
			continue
		}
		_, appPort, _ := net.SplitHostPort(c.Apps[j].Address)
		env := maps.Clone(s.Env)
		if env == nil {
			env = map[string]string{}
		}
		env["TURBO_PORT"], env["TURBO_MFE_PORT"], env["TURBO_TASK_HAS_MFE_PROXY"] = appPort, appPort, "true"
		steps[i].Env = env
		served = true
	}
	if !served {
		return g, nil, nil
	}
	for _, n := range c.Notices {
		fmt.Fprintf(stderr, "shinsoku: %s: %s\n", c.File, n)
	}
	g.Steps = steps
	return g, &c, nil
}

func startMicrofrontends(ctx context.Context, c *microfrontends.Config, stderr io.Writer) (func(), error) {
	if c == nil {
		return func() {}, nil
	}
	p, err := microfrontends.Listen(ctx, *c, stderr)
	if err != nil {
		return nil, badUsage(err.Error())
	}
	apps := make([]string, len(c.Apps))
	for i, a := range c.Apps {
		apps[i] = a.Name
	}
	fmt.Fprintf(stderr, "shinsoku: microfrontends proxy on http://localhost:%d for %s (%s)\n", c.Port, strings.Join(apps, ", "), c.File)
	return func() {
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if err := p.Close(stop); err != nil {
			fmt.Fprintf(stderr, "shinsoku: microfrontends proxy: %v\n", err)
		}
	}, nil
}

type routeJSON struct {
	Name    string   `json:"name"`
	Package string   `json:"package"`
	Task    string   `json:"task"`
	Address string   `json:"address"`
	Paths   []string `json:"paths"`
	Default bool     `json:"default,omitempty"`
}

func microfrontendsCmd(env Env, args []string, stdout io.Writer) error {
	fs := flagSet(microfrontendsCommand)
	asJSON := fs.Bool("json", false, "")
	cwd := fs.String("cwd", "", "")
	rest, err := parseArgs(microfrontendsCommand, fs, args)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return badUsage(fmt.Sprintf("shinsoku microfrontends takes no arguments, not %q", rest[0]))
	}
	if env, err = env.at(*cwd); err != nil {
		return err
	}
	c, _, ok, err := findMicrofrontends(env)
	if err != nil {
		return err
	}
	if !ok {
		return badUsage(fmt.Sprintf("no microfrontends.json in a workspace package of %s", env.Dir))
	}
	routes := make([]routeJSON, len(c.Apps))
	for i, a := range c.Apps {
		routes[i] = routeJSON{Name: a.Name, Package: a.Package, Task: a.Task, Address: a.Address, Paths: slices.Clone(a.Paths), Default: a.Default}
		if routes[i].Paths == nil {
			routes[i].Paths = []string{}
		}
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(struct {
			File string      `json:"file"`
			Port int         `json:"port"`
			Apps []routeJSON `json:"applications"`
		}{c.File, c.Port, routes})
	}
	fmt.Fprintf(stdout, "proxy http://localhost:%s  %s\n", strconv.Itoa(c.Port), c.File)
	for _, r := range routes {
		paths := strings.Join(r.Paths, ", ")
		if r.Default {
			paths = "every other path"
		}
		fmt.Fprintf(stdout, "%s  %s#%s  %s  %s\n", r.Name, r.Package, r.Task, r.Address, paths)
	}
	return nil
}
