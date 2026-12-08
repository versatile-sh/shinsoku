//go:build darwin

package fingerprint

import (
	iofs "io/fs"
	"syscall"
	"time"
)

func changeTime(_ string, info iofs.FileInfo) (time.Time, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return time.Time{}, false
	}
	return time.Unix(st.Ctimespec.Sec, st.Ctimespec.Nsec), true
}

func stampOf(_ string, info iofs.FileInfo) (stamp, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() {
		return stamp{}, false
	}
	return stamp{
		dev: uint64(uint32(st.Dev)), ino: st.Ino, mode: uint64(st.Mode), size: st.Size,
		mtime: st.Mtimespec.Sec*1e9 + st.Mtimespec.Nsec, ctime: st.Ctimespec.Sec*1e9 + st.Ctimespec.Nsec,
	}, true
}
