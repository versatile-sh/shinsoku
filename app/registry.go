package app

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	cachefs "github.com/versatile-sh/shinsoku/cache/fs"
	"github.com/versatile-sh/shinsoku/config/jsonfile"
	"github.com/versatile-sh/shinsoku/config/yamlfile"
	"github.com/versatile-sh/shinsoku/exec/local"
	"github.com/versatile-sh/shinsoku/gitrepo"
	"github.com/versatile-sh/shinsoku/golist"
	"github.com/versatile-sh/shinsoku/port"
	jsonreport "github.com/versatile-sh/shinsoku/report/json"
	textreport "github.com/versatile-sh/shinsoku/report/text"
	"github.com/versatile-sh/shinsoku/source/mise"
	"github.com/versatile-sh/shinsoku/store/fs"
	"github.com/versatile-sh/shinsoku/workspace"
)

// Registry holds the adapters by name; Fallbacks are the config formats read only when no Formats file exists.
// Commands runs the go listings and tool commands a cache key reads; HTTP posts the OpenTelemetry export (nil: default).
type Registry struct {
	Sources   map[string]port.StepSource
	Executors map[string]port.Executor
	Reporters map[string]port.Reporter
	Repo      port.Repo
	Formats   []port.ConfigFormat
	Fallbacks []port.ConfigFormat
	Caches    map[string]func(root string) port.Cache
	Commands  golist.Runner
	Workspace port.WorkspaceReader
	HTTP      *http.Client
}

// DefaultRegistry wires the adapters this build ships; environ is what every step inherits.
func DefaultRegistry(environ []string) Registry {
	return Registry{
		Sources:   map[string]port.StepSource{"mise": mise.Source{}},
		Executors: map[string]port.Executor{"local": local.Executor{Environ: environ}},
		Reporters: map[string]port.Reporter{"text": textreport.Reporter{Tail: fs.Tail, Lines: 20}, "json": jsonreport.Reporter{}},
		Repo:      gitrepo.Repo{},
		Formats:   []port.ConfigFormat{yamlfile.Format{}, jsonfile.Format{}},
		Fallbacks: turboFiles(environ),
		Caches:    map[string]func(root string) port.Cache{cachefs.Name: func(root string) port.Cache { return cachefs.Cache{Root: root} }},
		Commands:  golist.CLI{Environ: environ},
		Workspace: Env{Environ: environ}.workspaceFiles(),
	}
}

func (env Env) workspaceFiles() workspace.Reader {
	v, _ := env.lookup("TURBO_DANGEROUSLY_DISABLE_PACKAGE_MANAGER_CHECK")
	on, err := envBool(v)
	return workspace.Reader{AnyManager: on && err == nil}
}

func turboFiles(environ []string) []port.ConfigFormat {
	if file, _ := (Env{Environ: environ}).lookup("TURBO_ROOT_TURBO_JSON"); file != "" {
		return []port.ConfigFormat{jsonfile.Turbo{Name: file}}
	}
	return []port.ConfigFormat{jsonfile.Turbo{Name: "turbo.json"}, jsonfile.Turbo{Name: "turbo.jsonc"}}
}

func (r Registry) source(spec string) (port.StepSource, string, error) {
	name, arg, ok := strings.Cut(spec, ":")
	if !ok || arg == "" {
		return nil, "", badUsage(fmt.Sprintf("--from %q: expected <source>:<arg>, for example mise:check", spec))
	}
	s, found := r.Sources[name]
	if !found {
		return nil, "", badUsage(fmt.Sprintf("--from %q: unknown source %q, known: %s", spec, name, strings.Join(slices.Sorted(maps.Keys(r.Sources)), ", ")))
	}
	return s, arg, nil
}

func (r Registry) reporter(asJSON bool) port.Reporter {
	if asJSON {
		return r.Reporters["json"]
	}
	return r.Reporters["text"]
}
