//go:build !linux

package daemon

import (
	"time"

	"github.com/versatile-sh/shinsoku/port"
)

// Changes would watch Root with inotify; on this system Start reports ErrUnsupported and the caller polls instead.
type Changes struct {
	Root       string
	Skip       func(dir string) bool
	MaxWatches int
	Ticker     func(d time.Duration) (<-chan time.Time, func())
	Now        port.Clock
}

// Start reports that this system has no inotify.
func (Changes) Start() (port.Watcher, error) { return nil, ErrUnsupported }
