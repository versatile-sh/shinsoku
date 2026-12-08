//go:build !linux

package fingerprint

import (
	iofs "io/fs"
	"time"
)

func changeTime(iofs.FileInfo) (time.Time, bool) {
	return time.Time{}, false
}
