package port

import "context"

// Lost is the path a Watcher emits when it may have missed a change, such as an overflowed event queue: everything reruns.
const Lost = "\x00lost"

// Watcher reports changed files under its root until ctx ends: each call of emit is one batch of paths, relative to the
// root and slash-separated, in any order; it returns nil when ctx ends, an error when it cannot watch.
type Watcher interface {
	Watch(ctx context.Context, emit func(paths []string)) error
}
