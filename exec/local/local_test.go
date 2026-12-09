//go:build unix

package local_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/exec/local"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

func invocation(t *testing.T, step port.Step) port.Invocation {
	t.Helper()
	dir := t.TempDir()
	return port.Invocation{Step: step, Dir: dir, Log: filepath.Join(dir, "step.log"), TmpDir: filepath.Join(dir, "tmp", step.ID)}
}

func readLog(t *testing.T, inv port.Invocation) string {
	t.Helper()
	data, err := os.ReadFile(inv.Log)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestCommandsRunInOrderWithEnvAndTmpdir(t *testing.T) {
	inv := invocation(t, port.Step{ID: "a", Run: []string{"echo first", `echo "$FOO $BASE"`, `test -d "$TMPDIR" && echo "$TMPDIR"`}, Env: map[string]string{"FOO": "bar"}})
	out := local.Executor{Environ: []string{"BASE=inherited", "PATH=" + os.Getenv("PATH")}}.Execute(t.Context(), inv)
	if out.Status != schema.StatusPassed || out.ExitCode != 0 {
		t.Fatalf("outcome %+v", out)
	}
	log := readLog(t, inv)
	for _, want := range []string{"$ echo first\nfirst\n", "bar inherited\n", inv.TmpDir + "\n"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
	if _, err := os.Stat(inv.TmpDir); !os.IsNotExist(err) {
		t.Errorf("TMPDIR of a passed step kept: %v", err)
	}
}

func TestFirstFailureStopsTheStep(t *testing.T) {
	inv := invocation(t, port.Step{ID: "a", Run: []string{"echo one", "exit 3", "echo never"}})
	out := local.Executor{Environ: os.Environ()}.Execute(t.Context(), inv)
	if out.Status != schema.StatusFailed || out.ExitCode != 3 {
		t.Fatalf("outcome %+v", out)
	}
	if strings.Contains(readLog(t, inv), "never") {
		t.Fatal("a command after the failure ran")
	}
}

func TestRusageIsRecorded(t *testing.T) {
	inv := invocation(t, port.Step{ID: "a", Run: []string{"i=0; while [ $i -lt 20000 ]; do i=$((i+1)); done"}})
	out := local.Executor{Environ: os.Environ()}.Execute(t.Context(), inv)
	if out.Status != schema.StatusPassed || out.PeakRSSKiB <= 0 || out.UserCPU+out.SystemCPU <= 0 {
		t.Fatalf("outcome %+v", out)
	}
}

func alive(pid int) bool {
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	state := strings.TrimSpace(string(out))
	return err == nil && state != "" && state[0] != 'Z'
}

func childPID(t *testing.T, inv port.Invocation) int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(inv.Dir, "child.pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

func waitDead(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for alive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("background child %d survived", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTimeoutKillsTheWholeProcessGroup(t *testing.T) {
	inv := invocation(t, port.Step{ID: "slow", Run: []string{`sleep 300 & echo $! > child.pid; wait`}, Timeout: 300 * time.Millisecond})
	out := local.Executor{Environ: os.Environ()}.Execute(t.Context(), inv)
	if out.Status != schema.StatusTimedOut || out.ExitCode != schema.NoExit {
		t.Fatalf("outcome %+v", out)
	}
	waitDead(t, childPID(t, inv))
	if !strings.Contains(readLog(t, inv), "timed out") {
		t.Error("log does not say the step timed out")
	}
}

func TestCancellationKillsTheWholeProcessGroup(t *testing.T) {
	inv := invocation(t, port.Step{ID: "slow", Run: []string{`sleep 300 & echo $! > child.pid; wait`}})
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	out := local.Executor{Environ: os.Environ()}.Execute(ctx, inv)
	if out.Status != schema.StatusCancelled || out.ExitCode != schema.NoExit {
		t.Fatalf("outcome %+v", out)
	}
	waitDead(t, childPID(t, inv))
}

func TestBackgroundProcessesDieWithTheirStep(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	inv := port.Invocation{Step: port.Step{ID: "bg", Run: []string{"sleep 30 & echo $! > " + pidFile}}, Dir: dir, Log: filepath.Join(dir, "bg.log"), TmpDir: filepath.Join(dir, "tmp")}
	if out := (local.Executor{Environ: os.Environ()}).Execute(t.Context(), inv); out.Status != schema.StatusPassed {
		t.Fatalf("outcome %+v", out)
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	waitDead(t, pid)
}

func TestAStepDiesWhenGateIsKilled(t *testing.T) {
	killGate(t, "^TestAStepDiesWhenGateIsKilled$", true)
}

func TestAStepDiesWhenItsKilledGateIsNotReaped(t *testing.T) {
	killGate(t, "^TestAStepDiesWhenItsKilledGateIsNotReaped$", false)
}

func killGate(t *testing.T, name string, reap bool) {
	t.Helper()
	if dir := os.Getenv("SHINSOKU_TEST_KILLED"); dir != "" {
		inv := port.Invocation{Step: port.Step{ID: "orphan", Run: []string{"echo $$ > child.pid; exec sleep 300"}}, Dir: dir, Log: filepath.Join(dir, "orphan.log"), TmpDir: filepath.Join(dir, "tmp")}
		local.Executor{Environ: os.Environ()}.Execute(context.Background(), inv)
		return
	}
	dir := t.TempDir()
	helper := exec.CommandContext(t.Context(), os.Args[0], "-test.run="+name)
	helper.Env = append(os.Environ(), "SHINSOKU_TEST_KILLED="+dir)
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = helper.Process.Kill()
		_ = helper.Wait()
	})
	inv := port.Invocation{Dir: dir}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if raw, err := os.ReadFile(filepath.Join(dir, "child.pid")); err == nil && strings.HasSuffix(string(raw), "\n") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the helper shinsoku never started its step")
		}
	}
	pid := childPID(t, inv)
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	if err := helper.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if reap {
		_ = helper.Wait()
	}
	waitDead(t, pid)
}

func stdinFile(t *testing.T, text string) *os.File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "in")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestAnInteractiveStepReadsTheInputItIsGiven(t *testing.T) {
	inv := invocation(t, port.Step{ID: "a", Run: []string{"read line; echo got:$line"}, Persistent: true, Interactive: true})
	inv.Stdin = stdinFile(t, "hello\n")
	out := local.Executor{Environ: os.Environ()}.Execute(t.Context(), inv)
	if out.Status != schema.StatusPassed || !strings.Contains(readLog(t, inv), "got:hello\n") {
		t.Fatalf("outcome %+v\n%s", out, readLog(t, inv))
	}
}

func TestAStepThatIsNotInteractiveGetsNoInput(t *testing.T) {
	inv := invocation(t, port.Step{ID: "a", Run: []string{"read line; echo got:$line"}})
	inv.Stdin = stdinFile(t, "hello\n")
	out := local.Executor{Environ: os.Environ()}.Execute(t.Context(), inv)
	if strings.Contains(readLog(t, inv), "got:hello") {
		t.Fatalf("outcome %+v\n%s", out, readLog(t, inv))
	}
}
