//go:build !linux

package daemon

import (
	"context"
	"io"
	"os"
	"time"

	"github.com/versatile-sh/shinsoku/port"
)

// Defaults of a daemon: it exits after this long with no request, and watches at most this many folders.
const (
	DefaultIdle       = 30 * time.Minute
	DefaultMaxWatches = 100000
)

// Options configure one daemon.
type Options struct {
	Root       string
	Version    string
	Environ    []string
	Idle       time.Duration
	MaxWatches int
	Quiet      time.Duration
	Log        io.Writer
	Now        port.Clock
}

// Serve reports that this system has no daemon.
func Serve(context.Context, Options) error { return ErrUnsupported }

// Stop reports that this system has no daemon.
func Stop(string, string) error { return ErrUnsupported }

// Query reports that this system has no daemon.
func Query(string, string) (Status, error) { return Status{}, ErrUnsupported }

// Held is false: no daemon runs on this system.
func Held(string) bool { return false }

// Session is the daemon side of one run; on this system there is none.
type Session struct{}

// Open returns nil: without a daemon every run scans.
func Open([]string, []string, string, port.Clock) *Session { return nil }

// OpenIn returns nil: without a daemon every run scans.
func OpenIn(string, []string, []string, string, port.Clock) *Session { return nil }

// Replay never serves here.
func (*Session) Replay(io.Writer) (int, bool) { return 0, false }

// Root is empty here.
func (*Session) Root() string { return "" }

// Quiet is false here.
func (*Session) Quiet() bool { return false }

// Keep keeps nothing here.
func (*Session) Keep(Record) bool { return false }

// StampOf stats path without following a final symlink.
func StampOf(path string) Stamp {
	info, err := os.Lstat(path)
	if err != nil {
		return Stamp{Path: path}
	}
	return Stamp{Path: path, Exists: true, Size: info.Size(), Mtime: info.ModTime().UnixNano(), Mode: uint32(info.Mode())}
}
