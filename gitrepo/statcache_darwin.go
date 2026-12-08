//go:build darwin

package gitrepo

import (
	"os"
	"syscall"
)

func stampOf(format string, fi os.FileInfo) (stamp, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return stamp{}, false
	}
	return stamp{format, st.Size, st.Mtimespec.Nano(), st.Ctimespec.Nano(), st.Ino, uint64(uint32(st.Dev)), uint32(st.Mode)}, true
}
