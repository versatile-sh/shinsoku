package local_test

import (
	"os"
	"regexp"
	"strconv"
	"testing"

	"github.com/versatile-sh/shinsoku/exec/local"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

var timePeak = regexp.MustCompile(`(\d+)\s+maximum resident set size`)

func TestPeakMemoryAgreesWithTimeOfTheSameCommand(t *testing.T) {
	alloc := `/usr/bin/time -l perl -e '$x = "a" x (128 * 1024 * 1024); print length($x), "\n"'`
	inv := invocation(t, port.Step{ID: "a", Run: []string{alloc}})
	out := local.Executor{Environ: os.Environ()}.Execute(t.Context(), inv)
	if out.Status != schema.StatusPassed {
		t.Fatalf("outcome %+v\n%s", out, readLog(t, inv))
	}
	m := timePeak.FindStringSubmatch(readLog(t, inv))
	if m == nil {
		t.Fatalf("no peak in the output of time:\n%s", readLog(t, inv))
	}
	bytes, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	want := bytes / 1024
	if want < 128*1024 || out.PeakRSSKiB < want*9/10 || out.PeakRSSKiB > want*11/10 {
		t.Fatalf("peak %d KiB, time -l says %d KiB", out.PeakRSSKiB, want)
	}
}
