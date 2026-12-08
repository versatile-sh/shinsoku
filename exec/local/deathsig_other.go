//go:build unix && !linux

package local

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

const guardScript = `while kill -0 "$1" 2>/dev/null; do sleep 0.2; done; kill -9 -- "-$2"`

func dieWithGate(*syscall.SysProcAttr) {}

func guardGroup(pgid int) func() {
	guard := exec.Command("/bin/sh", "-c", guardScript, "sh", strconv.Itoa(os.Getpid()), strconv.Itoa(pgid))
	guard.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if guard.Start() != nil {
		return func() {}
	}
	return func() {
		_ = syscall.Kill(-guard.Process.Pid, syscall.SIGKILL)
		_ = guard.Wait()
	}
}
