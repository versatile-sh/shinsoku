package fs

import (
	"errors"
	"os"
	"syscall"
	"time"
)

const errSharingViolation = syscall.Errno(32)

func replace(from, to string) error {
	var err error
	for range 100 {
		if err = os.Rename(from, to); err == nil || !busy(err) {
			return err
		}
		time.Sleep(5 * time.Millisecond)
	}
	return err
}

func busy(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, errSharingViolation)
}
