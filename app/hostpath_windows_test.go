//go:build windows

package app_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func hostPath(p string) string {
	s := filepath.ToSlash(strings.TrimSpace(p))
	if strings.HasPrefix(s, "/") {
		if out, err := exec.Command("cygpath", "-w", s).Output(); err == nil {
			return strings.TrimSpace(string(out))
		}
	}
	switch {
	case strings.HasPrefix(s, "/tmp/"):
		return filepath.Join(os.TempDir(), filepath.FromSlash(strings.TrimPrefix(s, "/tmp/")))
	case len(s) >= 4 && s[0] == '/' && s[2] == '/' && letter(s[1]):
		return filepath.Join(strings.ToUpper(s[1:2])+`:\`, filepath.FromSlash(s[3:]))
	default:
		return p
	}
}

func letter(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}
