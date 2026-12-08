package daemon

import (
	"context"
	"errors"
	"maps"
	"slices"
	"syscall"
	"time"

	"github.com/versatile-sh/shinsoku/port"
)

// Collect is how often a started Changes reads the event queue.
const Collect = 50 * time.Millisecond

// Changes watches Root with the inotify watcher of the daemon and emits the files created, changed or removed, never
// entering a folder Skip names; it emits port.Lost when it had to watch the tree again and may have missed a change.
type Changes struct {
	Root       string
	Skip       func(dir string) bool
	MaxWatches int
	Ticker     func(d time.Duration) (<-chan time.Time, func())
	Now        port.Clock
}

// Start watches the tree at once and returns the port.Watcher that emits from then on, or why inotify cannot watch it.
func (c Changes) Start() (port.Watcher, error) {
	if c.Ticker == nil || c.Now == nil {
		return nil, errors.New("watch: no ticker or no clock")
	}
	var st syscall.Stat_t
	if err := syscall.Stat(c.Root, &st); err != nil {
		return nil, err
	}
	limit := c.MaxWatches
	if limit <= 0 {
		limit = DefaultMaxWatches
	}
	w := &watcher{root: c.Root, dev: st.Dev, fd: -1, maxWatches: limit, quiet: quietFor, buf: make([]byte, 64<<10), now: c.Now,
		changed: map[string]bool{}, skip: c.Skip}
	if err := w.rewatch(""); err != nil {
		w.close()
		return nil, err
	}
	return started{w: w, ticker: c.Ticker}, nil
}

type started struct {
	w      *watcher
	ticker func(d time.Duration) (<-chan time.Time, func())
}

// Close stops watching; Watch closes too when it returns, and a second close does nothing.
func (s started) Close() error {
	s.w.close()
	return nil
}

func (s started) Watch(ctx context.Context, emit func(paths []string)) error {
	defer s.w.close()
	ticks, stop := s.ticker(Collect)
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticks:
		}
		paths, err := s.w.take()
		if err != nil {
			return err
		}
		if len(paths) > 0 {
			emit(paths)
		}
	}
}

func (w *watcher) take() ([]string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.drain()
	if w.broken != "" {
		return nil, errors.New(w.broken)
	}
	out := slices.Sorted(maps.Keys(w.changed))
	clear(w.changed)
	if w.lost != "" {
		w.lost = ""
		out = append(out, port.Lost)
	}
	return out, nil
}
