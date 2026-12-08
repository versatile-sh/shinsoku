package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogOrderAutoIsGroupedInCIAndTheFlagBeatsTheVariable(t *testing.T) {
	cases := []struct {
		flag    string
		environ []string
		want    string
	}{
		{"", nil, orderStream},
		{"", []string{"CI=true"}, orderGrouped},
		{"auto", []string{"CI=1"}, orderGrouped},
		{"", []string{"CI=true", "TURBO_LOG_ORDER=stream"}, orderStream},
		{"", []string{"TURBO_LOG_ORDER=grouped"}, orderGrouped},
		{"stream", []string{"CI=true", "TURBO_LOG_ORDER=grouped"}, orderStream},
		{"grouped", nil, orderGrouped},
	}
	for _, c := range cases {
		if got, err := (Env{Environ: c.environ}).logOrder(c.flag); err != nil || got != c.want {
			t.Errorf("flag %q env %v: %q %v, want %q", c.flag, c.environ, got, err, c.want)
		}
	}
	if _, err := (Env{Environ: []string{"TURBO_LOG_ORDER=loud"}}).logOrder(""); err == nil || !strings.Contains(err.Error(), `TURBO_LOG_ORDER="loud"`) {
		t.Fatalf("a bad variable: %v", err)
	}
}

func TestTaskOutputPrefixesWholeLinesAndFlushesThePartialOne(t *testing.T) {
	var buf bytes.Buffer
	o := newTaskOutput(&lockedWriter{w: &buf}, orderGrouped, true, nil)
	o.emit(&buf, "web#build", []byte("one\ntw"))
	o.emit(&buf, "lint", []byte("x\n"))
	o.emit(&buf, "web#build", []byte("o\nthree"))
	o.flush(&buf, "web#build")
	o.flush(&buf, "lint")
	if got, want := buf.String(), "web:build: one\nlint: x\nweb:build: two\nweb:build: three\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	buf.Reset()
	o.emit(&buf, "a", bytes.Repeat([]byte("z"), partialCap))
	if got := buf.String(); got != "a: "+strings.Repeat("z", partialCap)+"\n" || len(o.partial) != 0 {
		t.Fatalf("a line without an end is cut at %d bytes: %d bytes out, %d held", partialCap, len(got), len(o.partial))
	}
	bare := newTaskOutput(&lockedWriter{w: &buf}, orderStream, false, nil)
	buf.Reset()
	bare.emit(&buf, "web#build", []byte("one\n"))
	if buf.String() != "one\n" {
		t.Fatalf("no prefix: %q", buf.String())
	}
	if newTaskOutput(&lockedWriter{w: &buf}, "", true, nil) != nil {
		t.Fatal("no order means no task output")
	}
}

func TestTaskOutputStreamsAFollowedLogBeforeItsEndAndReplaysAGroupedOne(t *testing.T) {
	dir := t.TempDir()
	logOf := func(id string) string { return filepath.Join(dir, id+".log") }
	for id, text := range map[string]string{"a": "a1\na2", "b": "b1\n"} {
		if err := os.WriteFile(logOf(id), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	w := &lockedWriter{w: &buf}
	stream := newTaskOutput(w, orderStream, true, logOf)
	stream.start("a")
	stream.finish("a", true)
	_, _ = w.Write([]byte("ok a\n"))
	stream.finish("b", false)
	stream.finish("missing", true)
	stream.close()
	if got, want := buf.String(), "a: a1\na: a2\nok a\n"; got != want {
		t.Fatalf("stream: got %q, want %q", got, want)
	}
	buf.Reset()
	grouped := newTaskOutput(w, orderGrouped, true, logOf)
	grouped.start("a")
	grouped.finish("b", true)
	grouped.finish("a", false)
	grouped.close()
	if got, want := buf.String(), "b: b1\n"; got != want {
		t.Fatalf("grouped: got %q, want %q", got, want)
	}
}
