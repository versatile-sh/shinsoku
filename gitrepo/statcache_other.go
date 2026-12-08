//go:build !linux

package gitrepo

import "os"

func stampOf(string, os.FileInfo) (stamp, bool) { return stamp{}, false }
