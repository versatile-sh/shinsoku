// Package microfrontends reads a microfrontends.json, routes a request path to the application that owns it and
// serves the local proxy that puts every application of the file behind one port.
package microfrontends

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Files are the names a configuration may have in a package folder, in the order they are looked for.
var Files = []string{"microfrontends.json", "microfrontends.jsonc"}

// DefaultProxyPort is the port of the local proxy when options.localProxyPort is not set.
const DefaultProxyPort = 3024

// DefaultTask is the task of an application's package that serves it in development.
const DefaultTask = "dev"

// Config is one microfrontends.json: the proxy port and the applications in file order; Notices name the keys
// read and not acted on.
type Config struct {
	File    string
	Port    int
	Apps    []App
	Notices []string
}

// App is one application: the workspace package and task that serve it, the address they listen on and the paths
// routed to it; the default application has no paths and takes every request no other one claims.
type App struct {
	Name    string
	Package string
	Task    string
	Address string
	Paths   []string
	Default bool
	routes  []route
}

var (
	topKeys     = keys{act: []string{"applications", "options"}, ignore: []string{"$schema", "version"}}
	optionKeys  = keys{act: []string{"localProxyPort"}, ignore: []string{"disableOverrides"}}
	appKeys     = keys{act: []string{"packageName", "development", "routing"}, ignore: []string{"assetPrefix", "projectId"}}
	devKeys     = keys{act: []string{"local", "task"}, ignore: []string{"fallback"}}
	routingKeys = keys{act: []string{"paths"}, ignore: []string{"group", "flag"}}
)

type keys struct{ act, ignore []string }

func (k keys) check(where string, obj map[string]json.RawMessage, notices *[]string) error {
	for _, name := range slices.Sorted(maps.Keys(obj)) {
		switch {
		case slices.Contains(k.act, name):
		case slices.Contains(k.ignore, name):
			*notices = append(*notices, fmt.Sprintf("%s%s is ignored", where, name))
		default:
			return fmt.Errorf("%s%s is not a key shinsoku reads (it reads %s; it ignores %s)", where, name, strings.Join(k.act, ", "), strings.Join(k.ignore, ", "))
		}
	}
	return nil
}

func object(data json.RawMessage, where string) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
		return nil, fmt.Errorf("%s must be an object", strings.TrimSuffix(where, "."))
	}
	return obj, nil
}

// Parse reads the configuration in data, named file in errors; JSONC must be stripped first.
func Parse(file string, data []byte) (Config, error) {
	c, err := parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", file, err)
	}
	c.File = file
	return c, nil
}

func parse(data []byte) (Config, error) {
	c := Config{Port: DefaultProxyPort}
	top, err := object(data, "the file")
	if err != nil {
		return Config{}, err
	}
	if err := topKeys.check("", top, &c.Notices); err != nil {
		return Config{}, err
	}
	if raw, ok := top["options"]; ok {
		opts, err := object(raw, "options.")
		if err != nil {
			return Config{}, err
		}
		if err := optionKeys.check("options.", opts, &c.Notices); err != nil {
			return Config{}, err
		}
		if p, ok := opts["localProxyPort"]; ok {
			if err := json.Unmarshal(p, &c.Port); err != nil || c.Port < 1 || c.Port > 65535 {
				return Config{}, errors.New("options.localProxyPort must be a port number from 1 to 65535")
			}
		}
	}
	names, apps, err := ordered(top["applications"])
	if err != nil {
		return Config{}, err
	}
	for i, name := range names {
		app, err := parseApp(name, apps[i], &c.Notices)
		if err != nil {
			return Config{}, err
		}
		c.Apps = append(c.Apps, app)
	}
	return c, c.check()
}

func ordered(raw json.RawMessage) ([]string, []json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil, errors.New("applications is missing (fix: name each application with its development.local port)")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, nil, errors.New("applications must be an object of application name to settings")
	}
	var names []string
	var values []json.RawMessage
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, nil, err
		}
		if slices.Contains(names, t.(string)) {
			return nil, nil, fmt.Errorf("applications names %s twice (fix: one key per application)", t)
		}
		names, values = append(names, t.(string)), append(values, v)
	}
	return names, values, nil
}

func parseApp(name string, raw json.RawMessage, notices *[]string) (App, error) {
	where := "applications." + name + "."
	obj, err := object(raw, where)
	if err != nil {
		return App{}, err
	}
	if err := appKeys.check(where, obj, notices); err != nil {
		return App{}, err
	}
	app := App{Name: name, Package: name, Task: DefaultTask}
	if p, ok := obj["packageName"]; ok {
		if err := json.Unmarshal(p, &app.Package); err != nil || app.Package == "" {
			return App{}, fmt.Errorf("%spackageName must be a package name", where)
		}
	}
	dev, err := object(obj["development"], where+"development.")
	if err != nil {
		return App{}, fmt.Errorf("%sdevelopment.local is missing (fix: the port the application listens on, for example 3000)", where)
	}
	if err := devKeys.check(where+"development.", dev, notices); err != nil {
		return App{}, err
	}
	if app.Address, err = address(dev["local"]); err != nil {
		return App{}, fmt.Errorf("%sdevelopment.local: %w", where, err)
	}
	if t, ok := dev["task"]; ok {
		if err := json.Unmarshal(t, &app.Task); err != nil || app.Task == "" {
			return App{}, fmt.Errorf("%sdevelopment.task must be a task name", where)
		}
	}
	routing, ok := obj["routing"]
	if !ok {
		app.Default = true
		return app, nil
	}
	var groups []map[string]json.RawMessage
	if err := json.Unmarshal(routing, &groups); err != nil {
		return App{}, fmt.Errorf("%srouting must be a list of {paths: [...]}", where)
	}
	for i, g := range groups {
		at := fmt.Sprintf("%srouting[%d].", where, i)
		if err := routingKeys.check(at, g, notices); err != nil {
			return App{}, err
		}
		var paths []string
		if err := json.Unmarshal(g["paths"], &paths); err != nil || len(paths) == 0 {
			return App{}, fmt.Errorf("%spaths must be a list of paths such as /docs/:path*", at)
		}
		for _, p := range paths {
			r, err := compile(p)
			if err != nil {
				return App{}, fmt.Errorf("%spaths: %w", at, err)
			}
			app.Paths, app.routes = append(app.Paths, p), append(app.routes, r)
		}
	}
	if len(app.Paths) == 0 {
		return App{}, fmt.Errorf("%srouting lists no paths (fix: remove routing to make it the default application, or add paths)", where)
	}
	return app, nil
}

func address(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", errors.New("missing (fix: the port the application listens on, for example 3000)")
	}
	var port int
	if json.Unmarshal(raw, &port) == nil {
		return hostPort("localhost", strconv.Itoa(port))
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", errors.New("must be a port number or a host:port string")
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "http" || u.Port() == "" {
			return "", fmt.Errorf("%q: give an http URL with a port, a host:port or a port", s)
		}
		return hostPort(u.Hostname(), u.Port())
	}
	if host, p, err := net.SplitHostPort(s); err == nil {
		return hostPort(host, p)
	}
	return hostPort("localhost", s)
}

func hostPort(host, port string) (string, error) {
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("%q is not a port from 1 to 65535", port)
	}
	return net.JoinHostPort(host, port), nil
}

func (c Config) check() error {
	if len(c.Apps) == 0 {
		return errors.New("applications is empty")
	}
	var defaults []string
	seen, at := map[string]string{}, map[string]string{}
	for _, a := range c.Apps {
		if a.Default {
			defaults = append(defaults, a.Name)
		}
		if other, dup := seen[a.Package]; dup {
			return fmt.Errorf("applications %s and %s are both the package %s (fix: one application per package)", other, a.Name, a.Package)
		}
		seen[a.Package] = a.Name
		key := addressKey(a.Address)
		if key == addressKey(net.JoinHostPort("localhost", strconv.Itoa(c.Port))) {
			return fmt.Errorf("application %s listens on %s, the proxy's own port %d, so its requests would loop back into the proxy (fix: another development.local or options.localProxyPort)", a.Name, a.Address, c.Port)
		}
		if other, dup := at[key]; dup {
			return fmt.Errorf("applications %s and %s both listen on %s, so one would serve the other's paths (fix: one address per application)", other, a.Name, a.Address)
		}
		at[key] = a.Name
	}
	switch len(defaults) {
	case 1:
		return nil
	case 0:
		return errors.New("every application has routing, so none takes the other paths (fix: remove routing from the default application)")
	default:
		return fmt.Errorf("%s have no routing; exactly one application is the default (fix: add routing to all but one)", strings.Join(defaults, " and "))
	}
}

func addressKey(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if ip := net.ParseIP(host); strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback() {
		host = "loopback"
	}
	return strings.ToLower(host) + ":" + port
}

// Claims names the <package>#<task> steps the configuration in data serves, read leniently so a file that does
// not parse can still say which runs it concerns.
func Claims(data []byte) []string {
	var top struct {
		Applications map[string]json.RawMessage `json:"applications"`
	}
	if json.Unmarshal(data, &top) != nil {
		return nil
	}
	var out []string
	for name, raw := range top.Applications {
		var a struct {
			PackageName string `json:"packageName"`
			Development struct {
				Task string `json:"task"`
			} `json:"development"`
		}
		if json.Unmarshal(raw, &a) != nil {
			a.PackageName, a.Development.Task = "", ""
		}
		out = append(out, cmp.Or(a.PackageName, name)+"#"+cmp.Or(a.Development.Task, DefaultTask))
	}
	slices.Sort(out)
	return out
}

// Route returns the application that owns path: the first, in file order, with a path pattern that matches it, or
// the default application.
func (c Config) Route(path string) App {
	segs := split(path)
	for _, a := range c.Apps {
		for _, r := range a.routes {
			if r.match(segs) {
				return a
			}
		}
	}
	for _, a := range c.Apps {
		if a.Default {
			return a
		}
	}
	return App{}
}
