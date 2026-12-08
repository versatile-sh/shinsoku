//go:build !linux && !windows && !darwin

package fingerprint

import (
	iofs "io/fs"
	"time"
)

func changeTime(string, iofs.FileInfo) (time.Time, bool) {
	return time.Time{}, false
}

func stampOf(string, iofs.FileInfo) (stamp, bool) {
	return stamp{}, false
}
