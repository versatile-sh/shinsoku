//go:build !linux && !darwin

package fingerprint

import (
	iofs "io/fs"
	"time"
)

func changeTime(iofs.FileInfo) (time.Time, bool) {
	return time.Time{}, false
}

func stampOf(iofs.FileInfo) (stamp, bool) {
	return stamp{}, false
}
