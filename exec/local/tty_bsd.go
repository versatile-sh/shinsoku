//go:build unix && !linux

package local

import "syscall"

const getAttr = syscall.TIOCGETA
