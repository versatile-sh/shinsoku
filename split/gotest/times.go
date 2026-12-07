package gotest

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"
)

// Times holds recorded elapsed time per package and per top-level test of each package.
type Times struct {
	Packages map[string]time.Duration
	Tests    map[string]map[string]time.Duration
}

type event struct {
	Action      string
	Package     string
	Test        string
	Output      string
	Elapsed     *float64
	FailedBuild string
}

// ReadTimes parses a go test -json stream or a plain go test log; subtests fold into their top-level test.
// Build failures and cached replays give no time; a package without test files is recorded at zero.
func ReadTimes(r io.Reader) (Times, error) {
	t := Times{Packages: map[string]time.Duration{}, Tests: map[string]map[string]time.Duration{}}
	plain := map[string]time.Duration{}
	subtests := map[string]map[string]time.Duration{}
	cached := map[string]bool{}
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			if pkg := cachedPackage(trimmed); pkg != "" {
				cached[pkg] = true
			}
			t.add(trimmed, plain, subtests)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Times{}, fmt.Errorf("read test times: %w", err)
		}
	}
	for pkg, d := range plain {
		if _, ok := t.Packages[pkg]; !ok {
			t.Packages[pkg] = d
		}
	}
	for pkg, tests := range subtests {
		for name, d := range tests {
			if _, ok := t.Tests[pkg][name]; !ok {
				t.test(pkg, name, d)
			}
		}
	}
	for pkg := range cached {
		delete(t.Packages, pkg)
		delete(t.Tests, pkg)
	}
	return t, nil
}

func cachedPackage(line []byte) string {
	text := string(line)
	var e event
	if len(line) > 0 && line[0] == '{' && json.Unmarshal(line, &e) == nil {
		if e.Action != "output" || e.Test != "" {
			return ""
		}
		text = e.Output
	}
	fields := strings.Fields(text)
	if len(fields) >= 3 && (fields[0] == "ok" || fields[0] == "FAIL") && fields[2] == "(cached)" {
		return fields[1]
	}
	return ""
}

func (t Times) add(line []byte, plain map[string]time.Duration, subtests map[string]map[string]time.Duration) {
	var e event
	if len(line) > 0 && line[0] == '{' && json.Unmarshal(line, &e) == nil {
		if e.Action == "skip" && e.Test == "" && e.Package != "" {
			t.Packages[e.Package] += 0
			return
		}
		if (e.Action != "pass" && e.Action != "fail") || e.Package == "" || e.Elapsed == nil || e.FailedBuild != "" {
			return
		}
		d := seconds(*e.Elapsed)
		top, rest, isSub := strings.Cut(e.Test, "/")
		switch {
		case e.Test == "":
			t.Packages[e.Package] += d
		case isSub && strings.Contains(rest, "/"):
		case isSub:
			if subtests[e.Package] == nil {
				subtests[e.Package] = map[string]time.Duration{}
			}
			subtests[e.Package][top] += d
		default:
			t.test(e.Package, e.Test, d)
		}
		return
	}
	fields := strings.Fields(string(line))
	if len(fields) >= 3 && fields[0] == "?" && fields[2] == "[no" {
		plain[fields[1]] += 0
		return
	}
	if len(fields) < 3 || (fields[0] != "ok" && fields[0] != "FAIL") {
		return
	}
	d, err := time.ParseDuration(fields[2])
	if err != nil {
		return
	}
	plain[fields[1]] += d
}

func (t Times) test(pkg, name string, d time.Duration) {
	if t.Tests[pkg] == nil {
		t.Tests[pkg] = map[string]time.Duration{}
	}
	t.Tests[pkg][name] += d
}

func seconds(s float64) time.Duration {
	return time.Duration(math.Round(s * float64(time.Second)))
}
