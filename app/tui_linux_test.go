package app_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/schema"
)

const twoSteps = `version: 1
gates:
  check:
    steps:
      - id: alpha
        run: echo alpha-out
      - id: omega
        run: %s
        needs: [alpha]
`

type screen struct {
	mu      sync.Mutex
	text    strings.Builder
	changed chan struct{}
}

func (s *screen) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text.String()
}

func (s *screen) waitFor(t *testing.T, want string) {
	t.Helper()
	deadline := time.After(15 * time.Second)
	for !strings.Contains(s.String(), want) {
		select {
		case <-s.changed:
		case <-deadline:
			t.Fatalf("the terminal never showed %q; got %q", want, s.String())
		}
	}
}

func openPTY(t *testing.T) (*os.File, *os.File, *screen) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open a pseudo-terminal: %v", err)
	}
	ioctl := func(req uintptr, arg unsafe.Pointer) {
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), req, uintptr(arg)); e != 0 {
			t.Fatal(e)
		}
	}
	var unlock int32
	ioctl(syscall.TIOCSPTLCK, unsafe.Pointer(&unlock))
	var n uint32
	ioctl(syscall.TIOCGPTN, unsafe.Pointer(&n))
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	size := [4]uint16{30, 100}
	ioctl(syscall.TIOCSWINSZ, unsafe.Pointer(&size))
	scr := &screen{changed: make(chan struct{}, 1)}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			scr.mu.Lock()
			scr.text.Write(buf[:n])
			scr.mu.Unlock()
			select {
			case scr.changed <- struct{}{}:
			default:
			}
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = master.Close()
		_ = slave.Close()
	})
	return master, slave, scr
}

func termEnv(t *testing.T, dir string, extra ...string) app.Env {
	t.Helper()
	var environ []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CI=") && !strings.HasPrefix(kv, "TERM=") {
			environ = append(environ, kv)
		}
	}
	env := newEnv(t, dir)
	env.Environ = append(append(environ, extra...), "TERM=xterm")
	env.Registry = app.DefaultRegistry(env.Environ)
	return env
}

func gateDir(t *testing.T, second string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "shinsoku.yml"), []byte(fmt.Sprintf(twoSteps, second)), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func latestSteps(t *testing.T, dir string) map[string]schema.Status {
	t.Helper()
	runs, err := filepath.Glob(filepath.Join(dir, ".shinsoku", "runs", "*", "report.json"))
	if err != nil || len(runs) == 0 {
		t.Fatalf("no run record in %s: %v", dir, err)
	}
	r := cli(t, newEnv(t, dir), "report", "--json")
	got := map[string]schema.Status{}
	for _, s := range runReport(t, r).Steps {
		got[s.ID] = s.Status
	}
	return got
}

func TestTUIRunsATwoStepGateOnAPseudoTerminalAndExitsZero(t *testing.T) {
	dir := gateDir(t, "echo omega-out")
	_, slave, scr := openPTY(t)
	env := termEnv(t, dir)
	env.Terminal = slave
	r := cli(t, env, "run", "--ui=tui")
	if r.code != app.ExitOK {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	scr.waitFor(t, "omega")
	if !strings.Contains(scr.String(), "\x1b[?1049h") {
		t.Fatalf("the alternate screen was never entered: %q", scr.String())
	}
	if strings.Contains(r.stdout, "start    ") || !strings.Contains(r.stdout, "PASSED in ") || r.stderr != "" {
		t.Fatalf("stdout after the view:\n%s\nstderr:\n%s", r.stdout, r.stderr)
	}
	if got := latestSteps(t, dir); got["alpha"] != schema.StatusPassed || got["omega"] != schema.StatusPassed {
		t.Fatalf("record: %v", got)
	}
}

func TestTUIKeepsTheRunsExitCodeAndRecordWhenAStepFails(t *testing.T) {
	dir := gateDir(t, "exit 3")
	master, slave, scr := openPTY(t)
	env := termEnv(t, dir)
	env.Terminal = slave
	done := make(chan result, 1)
	go func() { done <- cli(t, env, "run", "--ui=tui") }()
	scr.waitFor(t, "q quits and prints the summary")
	if _, err := master.Write([]byte("q")); err != nil {
		t.Fatal(err)
	}
	var r result
	select {
	case r = <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("q did not close the view")
	}
	if r.code != app.ExitFail || !strings.Contains(r.stdout, "FAILED in ") {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if got := latestSteps(t, dir); got["alpha"] != schema.StatusPassed || got["omega"] != schema.StatusFailed {
		t.Fatalf("record: %v", got)
	}
}

func TestTUIOnAPipeFallsBackToStreamWithOneWarning(t *testing.T) {
	dir := gateDir(t, "echo omega-out")
	stream := cli(t, termEnv(t, dir), "run", "--ui=stream")
	piped := cli(t, termEnv(t, dir), "run", "--ui=tui")
	if piped.code != stream.code || piped.code != app.ExitOK {
		t.Fatalf("exit codes: %d vs %d", piped.code, stream.code)
	}
	want := "shinsoku: --ui=tui unavailable (stdin and stdout must both be terminals), using --ui=stream\n"
	if piped.stderr != want {
		t.Fatalf("stderr %q, want %q", piped.stderr, want)
	}
	if stream.stderr != "" || strings.Contains(piped.stdout, "\x1b") || !strings.Contains(piped.stdout, "start    alpha") || !strings.Contains(piped.stdout, "ok       omega") {
		t.Fatalf("stream:\n%s\n%s\npiped:\n%s", stream.stdout, stream.stderr, piped.stdout)
	}
}

func TestTUIIsNotOpenedWhenCIIsSetOrTheUIIsStream(t *testing.T) {
	dir := gateDir(t, "echo omega-out")
	_, slave, scr := openPTY(t)
	ci := termEnv(t, dir, "CI=true")
	ci.Terminal = slave
	r := cli(t, ci, "run")
	if r.code != app.ExitOK || r.stderr != "" || !strings.Contains(r.stdout, "start    alpha") {
		t.Fatalf("CI: %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	plain := termEnv(t, dir)
	plain.Terminal = slave
	r = cli(t, plain, "run", "--ui=stream")
	if r.code != app.ExitOK || r.stderr != "" || !strings.Contains(r.stdout, "ok       omega") || strings.Contains(scr.String(), "\x1b[?1049h") {
		t.Fatalf("stream: %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
}

func TestUIKeyOfTheConfigurationAndTheFlagThatOverridesIt(t *testing.T) {
	dir := gateDir(t, "echo omega-out")
	cfg := filepath.Join(dir, "shinsoku.yml")
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, append([]byte("ui: tui\n"), data...), 0o644); err != nil {
		t.Fatal(err)
	}
	quiet := cli(t, termEnv(t, dir), "run")
	if quiet.code != app.ExitOK || quiet.stderr != "" || !strings.Contains(quiet.stdout, "start    alpha") {
		t.Fatalf("a configured ui on a pipe falls back silently: %d\n%s\n%s", quiet.code, quiet.stdout, quiet.stderr)
	}
	loud := cli(t, termEnv(t, dir), "run", "--ui", "tui")
	if !strings.Contains(loud.stderr, "--ui=tui unavailable") {
		t.Fatalf("an explicit flag warns: %q", loud.stderr)
	}
	bad := cli(t, termEnv(t, dir), "run", "--ui", "web")
	if bad.code != app.ExitUsage || !strings.Contains(bad.stderr, `--ui "web"`) {
		t.Fatalf("bad value: %d %q", bad.code, bad.stderr)
	}
}
