package app_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/app"
)

type record struct {
	Timestamp int64  `json:"timestamp"`
	Source    string `json:"source"`
	Level     string `json:"level"`
	Text      string `json:"text"`
}

func ndjson(t *testing.T, out string) []record {
	t.Helper()
	var recs []record
	for line := range strings.SplitSeq(strings.TrimSuffix(out, "\n"), "\n") {
		var r record
		dec := json.NewDecoder(strings.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&r); err != nil || r.Timestamp <= 0 || r.Source == "" || r.Level == "" {
			t.Fatalf("not a record: %q (%v)\n%s", line, err, out)
		}
		recs = append(recs, r)
	}
	return recs
}

func hasRecord(recs []record, source, level, text string) bool {
	return slices.ContainsFunc(recs, func(r record) bool {
		return r.Source == source && r.Level == level && strings.Contains(r.Text, text)
	})
}

func logFileRecords(t *testing.T, path string) []record {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var recs []record
	if err := json.Unmarshal(data, &recs); err != nil {
		t.Fatalf("%s is not a JSON array of records: %v\n%s", path, err, data)
	}
	return recs
}

func TestJSONPrintsOneRecordPerLineForTheRunAndItsTasks(t *testing.T) {
	r := cli(t, outputEnv(t), "run", "--json", "--concurrency=1")
	if r.code != app.ExitFail {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	recs := ndjson(t, r.stdout)
	for _, want := range []record{{Source: "a", Level: "stdout", Text: "one"}, {Source: "a", Level: "stdout", Text: "two"}, {Source: "b", Level: "stdout", Text: "bee"}, {Source: "bad", Level: "stdout", Text: "broke"}, {Source: "turbo", Level: "info", Text: "FAIL     bad"}} {
		if !hasRecord(recs, want.Source, want.Level, want.Text) {
			t.Fatalf("no %+v in:\n%s", want, r.stdout)
		}
	}
	if rep := runReport(t, r); len(rep.Steps) != 3 {
		t.Fatalf("report --json after run --json: %+v", rep)
	}
}

func TestJSONStripsEscapeSequencesFromTheText(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"shinsoku.yml": "version: 1\ngates:\n  check:\n    steps:\n      - id: c\n        run: printf '\\033[31mred\\033[0m\\n'\n"})
	r := cli(t, newEnv(t, dir), "run", "--json", "--no-cache")
	exact := slices.ContainsFunc(ndjson(t, r.stdout), func(rec record) bool { return rec.Source == "c" && rec.Text == "red" })
	if r.code != app.ExitOK || !exact || strings.Contains(r.stdout, `\u001b`) {
		t.Fatalf("exit %d\n%s", r.code, r.stdout)
	}
}

func TestJSONRecordsAnErrorThatStopsTheRun(t *testing.T) {
	r := cli(t, outputEnv(t), "run", "nosuchtask", "--json")
	if r.code != app.ExitUsage || !hasRecord(ndjson(t, r.stdout), "turbo", "error", "nosuchtask") {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestLogFileHoldsTheRecordsBesideTheTextOutput(t *testing.T) {
	env := outputEnv(t)
	path := filepath.Join(env.Dir, "out", "run.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := cli(t, env, "run", "--log-file=out/run.json", "--concurrency=1")
	if r.code != app.ExitFail || !strings.Contains(r.stdout, "a: one\n") {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	recs := logFileRecords(t, path)
	if !hasRecord(recs, "a", "stdout", "one") || !hasRecord(recs, "turbo", "info", "FAIL     bad") {
		t.Fatalf("records %+v", recs)
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v (%v): the log file must be owner-only", info.Mode(), err)
	}
}

func TestLogFileCombinesWithJSONAndDefaultsUnderTheStateFolder(t *testing.T) {
	env := outputEnv(t)
	r := cli(t, env, "run", "--json", "--log-file")
	if r.code != app.ExitFail {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	files, err := filepath.Glob(filepath.Join(env.Dir, ".shinsoku", "logs", "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("log files %v (%v)", files, err)
	}
	if got, want := len(logFileRecords(t, files[0])), len(ndjson(t, r.stdout)); got != want {
		t.Fatalf("the file holds %d records, stdout %d", got, want)
	}
}

func TestLogFileOutsideTheProjectIsRefusedBeforeAnyTaskRuns(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "run.json")
	for _, flag := range []string{"--log-file=../run.json", "--log-file=" + outside} {
		env := outputEnv(t)
		r := cli(t, env, "run", flag)
		if r.code != app.ExitUsage || !strings.Contains(r.stderr, "outside the project") {
			t.Fatalf("%s: exit %d\n%s%s", flag, r.code, r.stdout, r.stderr)
		}
		if _, err := os.Stat(filepath.Join(env.Dir, ".shinsoku", "runs")); !os.IsNotExist(err) {
			t.Fatalf("%s: a run started: %v", flag, err)
		}
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatalf("the file outside was written: %v", err)
	}
}

func TestLogFileThroughASymlinkThatLeavesTheProjectIsRefused(t *testing.T) {
	outside := t.TempDir()
	for name, link := range map[string]struct{ at, to, flag string }{
		"folder": {"out", outside, "--log-file=out/run.json"},
		"file":   {"run.json", filepath.Join(outside, "run.json"), "--log-file=run.json"},
	} {
		env := outputEnv(t)
		if err := os.Symlink(link.to, filepath.Join(env.Dir, link.at)); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symbolic links need developer mode on Windows: %v", err)
			}
			t.Fatal(err)
		}
		r := cli(t, env, "run", link.flag)
		if r.code != app.ExitUsage || !strings.Contains(r.stderr, "--log-file") {
			t.Fatalf("%s: exit %d\n%s%s", name, r.code, r.stdout, r.stderr)
		}
		if _, err := os.Stat(filepath.Join(outside, "run.json")); !os.IsNotExist(err) {
			t.Fatalf("%s: the file outside the project was written: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(env.Dir, ".shinsoku", "runs")); !os.IsNotExist(err) {
			t.Fatalf("%s: a run started: %v", name, err)
		}
	}
}

func TestAnInterruptedRunLeavesAParseableLogFile(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"shinsoku.yml": "version: 1\ngates:\n  check:\n    steps:\n      - id: slow\n        run: echo started; sleep 30\n"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	path := filepath.Join(dir, "run.json")
	env := newEnv(t, dir)
	done := make(chan int, 1)
	go func() {
		done <- app.Run(ctx, env, []string{"run", "--log-file=run.json", "--no-cache", "--log-order=stream"}, &strings.Builder{}, &strings.Builder{})
	}()
	deadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(readOrEmpty(path), "started") {
		if time.Now().After(deadline) {
			t.Fatalf("the task never logged:\n%s", readOrEmpty(path))
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("the run did not stop after its context was cancelled")
	}
	if recs := logFileRecords(t, path); !hasRecord(recs, "slow", "stdout", "started") {
		t.Fatalf("records %+v", recs)
	}
}

func readOrEmpty(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}
