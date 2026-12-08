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

const (
	stillActive      = 259
	queryLimitedInfo = 0x1000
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

func TestSleeperHelper(t *testing.T) {
	pidFile := os.Getenv("SHINSOKU_TEST_SLEEPER")
	if pidFile == "" {
		return
	}
	tmp := pidFile + ".tmp"
	if err := os.WriteFile(tmp, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644); err != nil {
		os.Exit(2)
	}
	if err := os.Rename(tmp, pidFile); err != nil {
		os.Exit(2)
	}
	time.Sleep(5 * time.Minute)
}

func sleeperStep(t *testing.T, id, pidFile, after string) port.Step {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	start := `"$SLEEPER_BIN" -test.run='^TestSleeperHelper$' & while [ ! -s "$SHINSOKU_TEST_SLEEPER" ]; do sleep 0.05; done`
	return port.Step{ID: id, Run: []string{start + after}, Env: map[string]string{
		"SLEEPER_BIN":           filepath.ToSlash(bin),
		"SHINSOKU_TEST_SLEEPER": filepath.ToSlash(pidFile),
	}}
}

func pidIn(t *testing.T, pidFile string) int {
	t.Helper()
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
	})
	return pid
}

func alive(pid int) bool {
	h, err := syscall.OpenProcess(queryLimitedInfo, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	var code uint32
	return syscall.GetExitCodeProcess(h, &code) == nil && code == stillActive
}

func waitDead(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for alive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("background process %d survived its step", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func needSh(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("these steps are sh scripts and sh is not on PATH")
	}
}

func TestCommandsRunInOrderWithEnvAndTempFolders(t *testing.T) {
	needSh(t)
	inv := invocation(t, port.Step{ID: "a", Run: []string{"echo first", `echo "$FOO $BASE"`, `test -d "$TMPDIR" && test "$TEMP" = "$TMPDIR" && test "$TMP" = "$TMPDIR" && echo temp-ok`}, Env: map[string]string{"FOO": "bar"}})
	out := local.Executor{Environ: append(os.Environ(), "BASE=inherited", "temp=stale")}.Execute(t.Context(), inv)
	if out.Status != schema.StatusPassed || out.ExitCode != 0 {
		t.Fatalf("outcome %+v\n%s", out, readLog(t, inv))
	}
	log := readLog(t, inv)
	for _, want := range []string{"$ echo first\nfirst\n", "bar inherited\n", "temp-ok\n"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
	if _, err := os.Stat(inv.TmpDir); !os.IsNotExist(err) {
		t.Errorf("TMPDIR of a passed step kept: %v", err)
	}
}

func TestAStepAppendsToTheLogItFinds(t *testing.T) {
	needSh(t)
	inv := invocation(t, port.Step{ID: "a", Run: []string{"echo second"}})
	if err := os.WriteFile(inv.Log, []byte("first\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := local.Executor{Environ: os.Environ()}.Execute(t.Context(), inv)
	if log := readLog(t, inv); out.Status != schema.StatusPassed || log != "first\n$ echo second\nsecond\n" {
		t.Fatalf("outcome %+v\n%q", out, log)
	}
}

func TestFirstFailureStopsTheStep(t *testing.T) {
	needSh(t)
	inv := invocation(t, port.Step{ID: "a", Run: []string{"echo one", "exit 3", "echo never"}})
	out := local.Executor{Environ: os.Environ()}.Execute(t.Context(), inv)
	if out.Status != schema.StatusFailed || out.ExitCode != 3 {
		t.Fatalf("outcome %+v", out)
	}
	if strings.Contains(readLog(t, inv), "never") {
		t.Fatal("a command after the failure ran")
	}
}

func TestCPUTimeAndPeakMemoryAreRecorded(t *testing.T) {
	needSh(t)
	inv := invocation(t, port.Step{ID: "a", Run: []string{"i=0; while [ $i -lt 20000 ]; do i=$((i+1)); done"}})
	out := local.Executor{Environ: os.Environ()}.Execute(t.Context(), inv)
	if out.Status != schema.StatusPassed || out.PeakRSSKiB <= 0 || out.UserCPU+out.SystemCPU <= 0 {
		t.Fatalf("outcome %+v", out)
	}
}

func TestAMachineWithoutShRunsTheCommandThroughCmd(t *testing.T) {
	system := filepath.Join(os.Getenv("SystemRoot"), "System32")
	t.Setenv("PATH", system)
	if _, err := exec.LookPath("sh"); err == nil {
		t.Skip("sh is in the system folder")
	}
	inv := invocation(t, port.Step{ID: "a", Run: []string{"echo %FOO%& exit /b 4"}, Env: map[string]string{"FOO": "from-cmd"}})
	out := local.Executor{Environ: os.Environ()}.Execute(t.Context(), inv)
	if out.Status != schema.StatusFailed || out.ExitCode != 4 || !strings.Contains(readLog(t, inv), "from-cmd") {
		t.Fatalf("outcome %+v\n%s", out, readLog(t, inv))
	}
}

func TestCmdKeepsTheQuotesOfACommandThatStartsWithAQuotedProgram(t *testing.T) {
	system := filepath.Join(os.Getenv("SystemRoot"), "System32")
	t.Setenv("PATH", system)
	if _, err := exec.LookPath("sh"); err == nil {
		t.Skip("sh is in the system folder")
	}
	inv := invocation(t, port.Step{ID: "a", Run: []string{`"` + filepath.Join(system, "cmd.exe") + `" /d /c echo "quoted-arg"`}})
	out := local.Executor{Environ: os.Environ()}.Execute(t.Context(), inv)
	if out.Status != schema.StatusPassed || !strings.Contains(readLog(t, inv), `"quoted-arg"`) {
		t.Fatalf("outcome %+v\n%s", out, readLog(t, inv))
	}
}

func TestTimeoutKillsTheWholeProcessTree(t *testing.T) {
	needSh(t)
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	step := sleeperStep(t, "slow", pidFile, "; wait")
	step.Timeout = 10 * time.Second
	inv := port.Invocation{Step: step, Dir: dir, Log: filepath.Join(dir, "slow.log"), TmpDir: filepath.Join(dir, "tmp")}
	out := local.Executor{Environ: os.Environ()}.Execute(t.Context(), inv)
	if out.Status != schema.StatusTimedOut || out.ExitCode != schema.NoExit {
		t.Fatalf("outcome %+v\n%s", out, readLog(t, inv))
	}
	waitDead(t, pidIn(t, pidFile))
	if !strings.Contains(readLog(t, inv), "timed out") {
		t.Error("log does not say the step timed out")
	}
}

func TestCancellationKillsTheWholeProcessTree(t *testing.T) {
	needSh(t)
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	inv := port.Invocation{Step: sleeperStep(t, "slow", pidFile, "; wait"), Dir: dir, Log: filepath.Join(dir, "slow.log"), TmpDir: filepath.Join(dir, "tmp")}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if raw, err := os.ReadFile(pidFile); err == nil && strings.HasSuffix(string(raw), "\n") {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	out := local.Executor{Environ: os.Environ()}.Execute(ctx, inv)
	if out.Status != schema.StatusCancelled || out.ExitCode != schema.NoExit {
		t.Fatalf("outcome %+v\n%s", out, readLog(t, inv))
	}
	waitDead(t, pidIn(t, pidFile))
}

func TestBackgroundProcessesDieWithTheirStep(t *testing.T) {
	needSh(t)
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	inv := port.Invocation{Step: sleeperStep(t, "bg", pidFile, ""), Dir: dir, Log: filepath.Join(dir, "bg.log"), TmpDir: filepath.Join(dir, "tmp")}
	if out := (local.Executor{Environ: os.Environ()}).Execute(t.Context(), inv); out.Status != schema.StatusPassed {
		t.Fatalf("outcome %+v\n%s", out, readLog(t, inv))
	}
	waitDead(t, pidIn(t, pidFile))
}

func TestAStepDiesWhenGateIsKilled(t *testing.T) {
	needSh(t)
	if dir := os.Getenv("SHINSOKU_TEST_KILLED"); dir != "" {
		step := sleeperStep(t, "orphan", filepath.Join(dir, "child.pid"), "; wait")
		inv := port.Invocation{Step: step, Dir: dir, Log: filepath.Join(dir, "orphan.log"), TmpDir: filepath.Join(dir, "tmp")}
		local.Executor{Environ: os.Environ()}.Execute(context.Background(), inv)
		return
	}
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	helper := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestAStepDiesWhenGateIsKilled$")
	helper.Env = append(os.Environ(), "SHINSOKU_TEST_KILLED="+dir)
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = helper.Process.Kill() })
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if raw, err := os.ReadFile(pidFile); err == nil && strings.HasSuffix(string(raw), "\n") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the helper shinsoku never started its step")
		}
	}
	pid := pidIn(t, pidFile)
	if err := helper.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = helper.Wait()
	waitDead(t, pid)
}
