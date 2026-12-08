package daemon

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/versatile-sh/shinsoku/port"
)

const (
	watchMask = syscall.IN_MODIFY | syscall.IN_ATTRIB | syscall.IN_CLOSE_WRITE | syscall.IN_CREATE | syscall.IN_DELETE |
		syscall.IN_DELETE_SELF | syscall.IN_MOVE_SELF | syscall.IN_MOVED_FROM | syscall.IN_MOVED_TO |
		syscall.IN_DONT_FOLLOW | syscall.IN_ONLYDIR
	maxHazards = 1024
	hardLink   = "a file has another hard link"
)

type watcher struct {
	mu         sync.Mutex
	root       string
	dev        uint64
	fd         int
	wds        map[int32]string
	epoch      uint64
	gen        uint64
	broken     string
	why        string
	started    time.Time
	last       time.Time
	hazards    map[string]string
	maxWatches int
	quiet      time.Duration
	paused     bool
	buf        []byte
	onRewatch  func(fd int)
	now        port.Clock
	changed    map[string]bool
	lost       string
	skip       func(rel string) bool
	fresh      bool
}

func newWatcher(root string, maxWatches int, now port.Clock) (*watcher, error) {
	var st syscall.Stat_t
	if err := syscall.Stat(root, &st); err != nil {
		return nil, err
	}
	w := &watcher{root: root, dev: st.Dev, fd: -1, maxWatches: maxWatches, quiet: quietFor, buf: make([]byte, 64<<10), now: now}
	if err := w.rewatch(""); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *watcher) newEpoch() uint64 {
	var b [8]byte
	f, err := os.Open("/dev/urandom")
	if err == nil {
		_, err = io.ReadFull(f, b[:])
		_ = f.Close()
	}
	if err != nil {
		return uint64(w.now().UnixNano())
	}
	return binary.LittleEndian.Uint64(b[:])
}

func (w *watcher) rewatch(why string) error {
	if w.fd >= 0 {
		_ = syscall.Close(w.fd)
	}
	w.wds, w.hazards, w.broken = map[int32]string{}, map[string]string{}, ""
	w.epoch, w.gen = w.newEpoch(), 0
	w.started = w.now()
	w.last = w.started
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		w.fd = -1
		w.broken = "inotify cannot start: " + err.Error()
		return errors.New(w.broken)
	}
	w.fd = fd
	if w.onRewatch != nil {
		w.onRewatch(fd)
	}
	w.walk("")
	if w.broken != "" {
		return errors.New(w.broken)
	}
	if w.changed != nil && why != "" {
		w.lost = why
	}
	w.why = why
	return nil
}

func watched(rel string) bool {
	switch {
	case rel == ".shinsoku" || rel == ".vtc":
		return false
	case rel == ".git" || rel == ".git/info" || rel == ".git/refs" || strings.HasPrefix(rel, ".git/refs/"):
		return true
	case strings.HasPrefix(rel, ".git/"):
		return false
	}
	return true
}

func inGit(rel string) bool {
	return rel == ".git" || strings.HasPrefix(rel, ".git/")
}

func (w *watcher) abs(rel string) string {
	if rel == "" {
		return w.root
	}
	return filepath.Join(w.root, rel)
}

func (w *watcher) walk(rel string) {
	if w.broken != "" || !watched(rel) || (rel != "" && w.skip != nil && w.skip(filepath.ToSlash(rel))) {
		return
	}
	abs := w.abs(rel)
	var st syscall.Stat_t
	if err := syscall.Lstat(abs, &st); err != nil || st.Mode&syscall.S_IFMT != syscall.S_IFDIR {
		return
	}
	if st.Dev != w.dev {
		w.broken = fmt.Sprintf("%s is on another file system", rel)
		return
	}
	if len(w.wds) >= w.maxWatches {
		w.broken = fmt.Sprintf("more than %d folders to watch", w.maxWatches)
		return
	}
	wd, err := syscall.InotifyAddWatch(w.fd, abs, watchMask)
	if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR) {
		return
	}
	if err != nil {
		w.broken = "a watch cannot be added: " + err.Error()
		return
	}
	if wd < 0 || wd > math.MaxInt32 {
		w.broken = "a watch descriptor is out of range"
		return
	}
	w.wds[int32(wd)] = rel
	entries, err := os.ReadDir(abs)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			w.broken = "a folder cannot be read: " + err.Error()
		}
		return
	}
	for _, e := range entries {
		child := filepath.Join(rel, e.Name())
		if e.IsDir() {
			w.walk(child)
			continue
		}
		if !inGit(child) {
			w.record(child)
			w.inspect(child)
		}
	}
}

func (w *watcher) inspect(rel string) {
	abs := w.abs(rel)
	var st syscall.Stat_t
	if err := syscall.Lstat(abs, &st); err != nil {
		delete(w.hazards, rel)
		return
	}
	switch st.Mode & syscall.S_IFMT {
	case syscall.S_IFLNK:
		if leaves(w.root, abs) {
			w.hazard(rel, "a symlink leaves the tree")
			return
		}
	case syscall.S_IFREG:
		if st.Nlink > 1 {
			w.hazard(rel, hardLink)
			return
		}
	}
	delete(w.hazards, rel)
}

func (w *watcher) hazard(rel, why string) {
	if w.changed != nil {
		if why == hardLink {
			w.broken = why + ": " + rel
		}
		return
	}
	w.hazards[rel] = why
	if len(w.hazards) > maxHazards {
		w.broken = "too many symlinks or hard links to follow"
	}
}

func leaves(root, link string) bool {
	target, err := os.Readlink(link)
	if err != nil {
		return true
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(link), target)
	}
	target = filepath.Clean(target)
	if !within(root, target) || unwatched(root, target) {
		return true
	}
	real, err := filepath.EvalSymlinks(link)
	if err != nil {
		return false
	}
	return !within(root, real) || unwatched(root, real)
}

func unwatched(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return true
	}
	rel = filepath.ToSlash(rel)
	for dir := path.Dir(rel); dir != "."; dir = path.Dir(dir) {
		if !watched(dir) {
			return true
		}
	}
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir() && !watched(rel)
}

func within(root, p string) bool {
	return p == root || strings.HasPrefix(p, root+string(filepath.Separator))
}

func (w *watcher) drain() {
	for w.fd >= 0 {
		n, err := syscall.Read(w.fd, w.buf)
		switch {
		case err == syscall.EINTR:
			continue
		case err == syscall.EAGAIN:
			return
		case err != nil:
			w.broken = "the event queue cannot be read: " + err.Error()
			return
		case n <= 0:
			return
		}
		if w.events(w.buf[:n]) {
			continue
		}
	}
}

func (w *watcher) events(b []byte) bool {
	const head = syscall.SizeofInotifyEvent
	for off := 0; off+head <= len(b); {
		ev := (*syscall.InotifyEvent)(unsafe.Pointer(&b[off]))
		name := ""
		if ev.Len > 0 {
			raw := b[off+head : off+head+int(ev.Len)]
			name = strings.TrimRight(string(raw), "\x00")
		}
		off += head + int(ev.Len)
		if ev.Mask&syscall.IN_Q_OVERFLOW != 0 {
			_ = w.rewatch("the event queue overflowed")
			return true
		}
		if w.event(ev.Wd, ev.Mask, name) {
			return true
		}
	}
	return false
}

func (w *watcher) event(wd int32, mask uint32, name string) bool {
	dir, known := w.wds[wd]
	if !known {
		return false
	}
	if mask&syscall.IN_IGNORED != 0 {
		delete(w.wds, wd)
		w.touch()
		if dir == "" {
			w.broken = "the root is gone"
		}
		return false
	}
	if mask&(syscall.IN_DELETE_SELF|syscall.IN_MOVE_SELF) != 0 {
		w.touch()
		if dir == "" {
			w.broken = "the root was removed or moved"
			return false
		}
		if mask&syscall.IN_MOVE_SELF != 0 {
			_ = w.rewatch("a folder moved")
			return true
		}
		return false
	}
	rel := filepath.Join(dir, name)
	if dir == "" && (name == ".shinsoku" || name == ".vtc") {
		return false
	}
	w.touch()
	if mask&syscall.IN_ISDIR != 0 {
		switch {
		case mask&syscall.IN_MOVED_FROM != 0:
			_ = w.rewatch("a folder moved")
			return true
		case mask&(syscall.IN_CREATE|syscall.IN_MOVED_TO) != 0:
			w.fresh = true
			w.walk(rel)
			w.fresh = false
		case mask&syscall.IN_DELETE != 0:
			for p := range w.hazards {
				if strings.HasPrefix(p, rel+"/") {
					delete(w.hazards, p)
				}
			}
		}
		return false
	}
	if inGit(rel) {
		return false
	}
	w.fresh = true
	w.record(rel)
	w.fresh = false
	if mask&(syscall.IN_DELETE|syscall.IN_MOVED_FROM) != 0 {
		delete(w.hazards, rel)
		return false
	}
	w.inspect(rel)
	return false
}

func (w *watcher) record(rel string) {
	if w.fresh && w.changed != nil {
		w.changed[filepath.ToSlash(rel)] = true
	}
}

func (w *watcher) touch() {
	w.gen++
	w.last = w.now()
}

func (w *watcher) answer() Answer {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := w.now()
	if skew := now.Round(0).Sub(w.started.Round(0)) - now.Sub(w.started); skew > time.Second || skew < -time.Second {
		_ = w.rewatch("the clock jumped")
	}
	w.drain()
	switch {
	case w.broken != "":
		return Answer{Reason: w.broken}
	case len(w.hazards) > 0:
		for p, why := range w.hazards {
			return Answer{Reason: why + ": " + p}
		}
	}
	return Answer{Token: Token{Epoch: w.epoch, Gen: w.gen}, Known: true, Quiet: now.Sub(w.last) >= w.quiet}
}

func (w *watcher) status() (Token, int, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.drain()
	state := "watching"
	if w.why != "" {
		state = "watching since a rewatch: " + w.why
	}
	if w.broken != "" {
		state = "unknown: " + w.broken
	}
	return Token{Epoch: w.epoch, Gen: w.gen}, len(w.wds), state
}

func (w *watcher) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fd >= 0 {
		_ = syscall.Close(w.fd)
		w.fd = -1
	}
	w.broken = "stopped"
}
