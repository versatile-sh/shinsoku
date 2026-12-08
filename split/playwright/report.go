package playwright

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/balance"
)

// Timing is one executed test: the final attempt's duration and how many retries that attempt is.
type Timing struct {
	ID       string
	Duration time.Duration
	Retries  int
}

type jsonReport struct {
	Suites []jsonSuite `json:"suites"`
}

type jsonSuite struct {
	Title  string      `json:"title"`
	Specs  []jsonSpec  `json:"specs"`
	Suites []jsonSuite `json:"suites"`
}

type jsonSpec struct {
	Title string     `json:"title"`
	File  string     `json:"file"`
	Line  int        `json:"line"`
	Tests []jsonTest `json:"tests"`
}

type jsonTest struct {
	ProjectName string       `json:"projectName"`
	Results     []jsonResult `json:"results"`
}

type jsonResult struct {
	Duration float64 `json:"duration"`
	Retry    int     `json:"retry"`
}

type parsed struct {
	test    Test
	results []jsonResult
}

func decodeReport(raw []byte) (jsonReport, error) {
	for i := 0; i < len(raw); i++ {
		if raw[i] != '{' || (i > 0 && raw[i-1] != '\n') {
			continue
		}
		var rep jsonReport
		dec := json.NewDecoder(bytes.NewReader(raw[i:]))
		if err := dec.Decode(&rep); err == nil {
			return rep, nil
		}
	}
	return jsonReport{}, fmt.Errorf("%w: playwright json report", ErrInvalidInput)
}

func parse(raw []byte) ([]parsed, error) {
	rep, err := decodeReport(raw)
	if err != nil {
		return nil, err
	}
	var out []parsed
	seen := map[string]bool{}
	err = walk(rep.Suites, nil, false, func(spec jsonSpec, test jsonTest, title string) error {
		id, err := ID(test.ProjectName, spec.File, spec.Line, title)
		if err != nil {
			return err
		}
		if seen[id] {
			return fmt.Errorf("%w: duplicate test %s", ErrInvalidInput, id)
		}
		seen[id] = true
		out = append(out, parsed{
			test:    Test{ID: id, Project: test.ProjectName, File: spec.File, Line: spec.Line, Title: title},
			results: test.Results,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func walk(suites []jsonSuite, ancestors []string, nested bool, visit func(jsonSpec, jsonTest, string) error) error {
	for _, suite := range suites {
		anc := ancestors
		if nested && suite.Title != "" {
			anc = append(append([]string{}, ancestors...), suite.Title)
		}
		for _, spec := range suite.Specs {
			if len(spec.Tests) == 0 {
				return fmt.Errorf("%w: spec %s:%d has no test", ErrInvalidInput, spec.File, spec.Line)
			}
			title := spec.Title
			if len(anc) > 0 {
				parts := append(append([]string{}, anc...), spec.Title)
				title = strings.Join(parts, Sep)
			}
			for _, test := range spec.Tests {
				if err := visit(spec, test, title); err != nil {
					return err
				}
			}
		}
		if err := walk(suite.Suites, anc, true, visit); err != nil {
			return err
		}
	}
	return nil
}

// Check reports planned ids that no shard ran, ids that ran more than once, and ids that ran but were not planned.
// Each report is one shard's JSON reporter document; a test counts only when it has a result.
func Check(planned []string, reports [][]byte) error {
	units := make([]balance.Unit, 0, len(planned))
	given := make(map[string]bool, len(planned))
	for _, id := range planned {
		if id == "" || given[id] {
			return fmt.Errorf("%w: planned id %q", ErrInvalidInput, id)
		}
		given[id] = true
		units = append(units, balance.Unit{ID: id})
	}
	shards := make([]balance.Shard, 0, len(reports))
	for _, raw := range reports {
		items, err := parse(raw)
		if err != nil {
			return err
		}
		var ids []string
		for _, item := range items {
			if len(item.results) == 0 {
				continue
			}
			ids = append(ids, item.test.ID)
		}
		shards = append(shards, balance.Shard{IDs: ids})
	}
	return balance.Verify(units, shards)
}

// ReadTimes returns each executed test's final attempt and the retry count of that attempt.
// Earlier attempts are not added into the duration; a test with no result is omitted.
func ReadTimes(reports [][]byte) ([]Timing, error) {
	var out []Timing
	seen := map[string]bool{}
	for _, raw := range reports {
		items, err := parse(raw)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if len(item.results) == 0 {
				continue
			}
			if seen[item.test.ID] {
				return nil, fmt.Errorf("test %s has more than one timing", item.test.ID)
			}
			seen[item.test.ID] = true
			d, n, err := finalAttempt(item.results)
			if err != nil {
				return nil, err
			}
			out = append(out, Timing{ID: item.test.ID, Duration: d, Retries: n})
		}
	}
	return out, nil
}

func finalAttempt(results []jsonResult) (time.Duration, int, error) {
	best := results[0]
	for _, result := range results[1:] {
		if result.Retry >= best.Retry {
			best = result
		}
	}
	if best.Duration < 0 || best.Retry < 0 {
		return 0, 0, fmt.Errorf("%w: negative duration or retry", ErrInvalidInput)
	}
	return time.Duration(math.Round(best.Duration * float64(time.Millisecond))), best.Retry, nil
}
