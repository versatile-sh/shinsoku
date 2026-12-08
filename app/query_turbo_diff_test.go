//go:build turbodiff

package app_test

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

const turboAffectedQuery = `{ affectedPackages(base: "%BASE%") { items { name reason { __typename ` +
	`... on FileChanged { filePath } ... on DependencyChanged { dependencyName } ` +
	`... on GlobalDepsChanged { filePath } ... on DefaultGlobalFileChanged { filePath } } } } }`

func turboAffected(t *testing.T, dir, base string) map[string]string {
	t.Helper()
	cmd := turboCommand("query", strings.ReplaceAll(turboAffectedQuery, "%BASE%", base))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("turbo query: %v", err)
	}
	var doc struct {
		Data struct {
			AffectedPackages struct {
				Items []struct {
					Name   string `json:"name"`
					Reason struct {
						Type       string `json:"__typename"`
						FilePath   string `json:"filePath"`
						Dependency string `json:"dependencyName"`
					} `json:"reason"`
				} `json:"items"`
			} `json:"affectedPackages"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out[slices.Index(out, '{'):], &doc); err != nil {
		t.Fatalf("turbo query: %v\n%s", err, out)
	}
	got := map[string]string{}
	for _, it := range doc.Data.AffectedPackages.Items {
		if it.Name == "//" {
			continue
		}
		switch r := it.Reason; r.Type {
		case "FileChanged":
			got[it.Name] = "file " + r.FilePath
		case "GlobalDepsChanged", "DefaultGlobalFileChanged":
			got[it.Name] = "global " + r.FilePath
		case "DependencyChanged":
			got[it.Name] = "dependency " + r.Dependency
		default:
			got[it.Name] = r.Type
		}
	}
	return got
}

func TestQueryAffectedReasonsMatchTurborepo(t *testing.T) {
	dir, extra := filterProject(t)
	cases := []struct {
		name  string
		base  string
		touch func()
	}{
		{"committed change in b", "HEAD~1", func() {}},
		{"untracked file in c", "HEAD", func() { writeFile(t, dir, "packages/c/new.txt", "x") }},
		{"root configuration file", "HEAD", func() { writeFile(t, dir, "turbo.json", `{"tasks":{"build":{"dependsOn":["^build"]}}}`) }},
	}
	for _, tc := range cases {
		tc.touch()
		want := turboAffected(t, dir, tc.base)
		q := queryJSON(t, cli(t, newEnv(t, dir, extra...), "query", "affected", "--base", tc.base, "--json"))
		got := map[string]string{}
		for _, p := range q.Packages {
			for _, r := range p.Reasons {
				var mapped string
				switch r.Kind {
				case "file", "global":
					mapped = r.Kind + " " + r.File
				case "dependency":
					mapped = "dependency " + r.Package
				}
				if mapped == want[p.Name] || got[p.Name] == "" {
					got[p.Name] = mapped
				}
			}
		}
		if !maps.Equal(got, want) {
			t.Errorf("%s: shinsoku %v, turbo %v", tc.name, got, want)
		}
	}
}
