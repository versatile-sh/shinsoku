//go:build !windows

package fs

import "os"

func replace(from, to string) error { return os.Rename(from, to) }
