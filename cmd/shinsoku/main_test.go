package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestTheDaemonClientInitialisesBeforeTheYAMLParser(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "shinsoku"+exeSuffix())
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	cmd := exec.Command(bin, "version")
	cmd.Env = append(os.Environ(), "GODEBUG=inittrace=1", "SHINSOKU_DAEMON=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	early, yaml := -1, -1
	for i, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.Contains(line, "shinsoku/cmd/shinsoku/early "):
			early = i
		case strings.Contains(line, "yaml/v3 "):
			yaml = i
		}
	}
	if early < 0 || yaml < 0 || early > yaml {
		t.Fatalf("init order: early at line %d, yaml at line %d:\n%s", early, yaml, out)
	}
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}
