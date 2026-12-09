// Package json renders runs and plans as JSON for scripts and CI.
package json

import (
	"encoding/json"
	"io"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

// Reporter implements port.Reporter with indented JSON.
type Reporter struct{}

type planStep struct {
	ID      string   `json:"id"`
	Run     []string `json:"run"`
	Needs   []string `json:"needs,omitempty"`
	Locks   []string `json:"locks,omitempty"`
	Isolate string   `json:"isolate,omitempty"`

	Inputs     []string `json:"inputs,omitempty"`
	Outputs    []string `json:"outputs,omitempty"`
	Env        []string `json:"env,omitempty"`
	With       []string `json:"with,omitempty"`
	NoCache    bool     `json:"noCache,omitempty"`
	Persistent bool     `json:"persistent,omitempty"`
	Tags       []string `json:"tags,omitempty"`
}

type plan struct {
	Gate  string            `json:"gate"`
	Waves [][]planStep      `json:"waves"`
	Cache *schema.CachePlan `json:"cache,omitempty"`
}

type run struct {
	Dir string `json:"dir"`
	schema.Report
}

// Run writes the report with the path of its run folder.
func (Reporter) Run(w io.Writer, dir port.RunDir, r schema.Report) error {
	return write(w, run{Dir: dir.Path, Report: r})
}

// Plan writes the waves of a gate and, when a cache is configured, the cache.
func (Reporter) Plan(w io.Writer, v port.PlanView) error {
	p := plan{Gate: v.Gate, Waves: make([][]planStep, len(v.Waves)), Cache: v.Cache}
	for i, wave := range v.Waves {
		p.Waves[i] = []planStep{}
		for _, s := range wave.Steps {
			p.Waves[i] = append(p.Waves[i], planStep{ID: s.ID, Run: s.Run, Needs: s.Needs, Locks: s.Locks, Isolate: s.Isolate, Inputs: s.Inputs, Outputs: s.Outputs, Env: s.Declared, With: s.With, NoCache: s.NoCache, Persistent: s.Persistent, Tags: s.Tags})
		}
	}
	return write(w, p)
}

func write(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
