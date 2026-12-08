package app

import (
	"encoding/json"
	iofs "io/fs"
	"os"
	"slices"
)

var frameworkPrefixes = map[string][]string{
	"next":             {"NEXT_PUBLIC_*"},
	"vite":             {"VITE_*"},
	"nuxt":             {"NUXT_*", "NITRO_*"},
	"gatsby":           {"GATSBY_*"},
	"astro":            {"PUBLIC_*"},
	"react-scripts":    {"REACT_APP_*"},
	"@vue/cli-service": {"VUE_APP_*"},
	"expo":             {"EXPO_PUBLIC_*"},
	"@redwoodjs/core":  {"REDWOOD_ENV_*"},
	"sanity":           {"SANITY_STUDIO_*"},
	"@sveltejs/kit":    {"PUBLIC_*"},
	"@solidjs/start":   {"VITE_*"},
}

func inferredEnv(dir string) []string {
	data, err := iofs.ReadFile(os.DirFS(dir), "package.json")
	if err != nil {
		return nil
	}
	var pkg struct {
		Dependencies    map[string]json.RawMessage `json:"dependencies"`
		DevDependencies map[string]json.RawMessage `json:"devDependencies"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return nil
	}
	var out []string
	for _, deps := range []map[string]json.RawMessage{pkg.Dependencies, pkg.DevDependencies} {
		for name := range deps {
			out = append(out, frameworkPrefixes[name]...)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
