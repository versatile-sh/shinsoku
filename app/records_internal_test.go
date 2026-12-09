package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTheLogFileIsAValidArrayAfterEveryRecord(t *testing.T) {
	dir := t.TempDir()
	env := Env{Dir: dir, Now: func() time.Time { return time.UnixMilli(1710000000000) }}
	var ndjson bytes.Buffer
	l, err := openRecordLog(env, &ndjson, "logs/run.json", true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.close() }()
	path := filepath.Join(dir, "logs", "run.json")
	for i, text := range []string{"first", "\x1b[1msecond\x1b[0m", "third \"quoted\"\r"} {
		l.add("web#build", levelStdout, text)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var recs []logRecord
		if err := json.Unmarshal(data, &recs); err != nil || len(recs) != i+1 {
			t.Fatalf("after record %d: %v\n%s", i+1, err, data)
		}
		if got := recs[i]; got.Timestamp != 1710000000000 || got.Source != "web#build" || got.Level != levelStdout || strings.ContainsAny(got.Text, "\x1b\r") {
			t.Fatalf("record %d: %+v", i+1, got)
		}
	}
	if lines := strings.Count(ndjson.String(), "\n"); lines != 3 {
		t.Fatalf("NDJSON has %d lines:\n%s", lines, ndjson.String())
	}
}

func TestARecordWriterSplitsLinesAndKeepsAPartialOne(t *testing.T) {
	var out bytes.Buffer
	l := &recordLog{now: time.Now, ndjson: &out}
	w := &recordWriter{log: l, level: levelInfo}
	_, _ = w.Write([]byte("one\ntw"))
	_, _ = w.Write([]byte("o\nthree"))
	w.flush()
	var texts []string
	for line := range strings.SplitSeq(strings.TrimSuffix(out.String(), "\n"), "\n") {
		var r logRecord
		if err := json.Unmarshal([]byte(line), &r); err != nil || r.Source != recordSource || r.Level != levelInfo {
			t.Fatalf("%q: %v", line, err)
		}
		texts = append(texts, r.Text)
	}
	if strings.Join(texts, ",") != "one,two,three" {
		t.Fatalf("texts %q", texts)
	}
}
