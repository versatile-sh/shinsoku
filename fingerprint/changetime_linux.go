//go:build linux

package fingerprint

import (
	iofs "io/fs"
	"syscall"
	"time"
)

func changeTime(info iofs.FileInfo) (time.Time, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return time.Time{}, false
	}
	return time.Unix(st.Ctim.Sec, st.Ctim.Nsec), true
}
