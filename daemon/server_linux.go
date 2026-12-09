package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/versatile-sh/shinsoku/port"
)

// Defaults of a daemon: it exits after this long with no request, and watches at most this many folders.
const (
	DefaultIdle       = 30 * time.Minute
	DefaultMaxWatches = 100000
)

var localFileSystems = map[int64]string{
	0xEF53:     "ext4",
	0x58465342: "xfs",
	0x9123683E: "btrfs",
	0x01021994: "tmpfs",
}

// Options configure one daemon; Quiet is how long the tree must be still before a run may keep a record, and Now is required.
// Other zero values take the defaults.
type Options struct {
	Root       string
	Version    string
	Environ    []string
	Idle       time.Duration
	MaxWatches int
	Quiet      time.Duration
	Log        io.Writer
	Now        port.Clock
	uid        int
	ready      func(*server)
}

type server struct {
	o      Options
	w      *watcher
	sock   string
	lfd    int
	exe    [sha256.Size]byte
	idle   *time.Timer
	stopMu sync.Once
	done   chan struct{}
}

// Serve watches o.Root and answers on its socket until ctx ends, a stop request comes or it is idle for o.Idle.
func Serve(ctx context.Context, o Options) error {
	if o.Now == nil {
		return errors.New("the daemon needs a clock")
	}
	root, err := filepath.EvalSymlinks(o.Root)
	if err != nil {
		return err
	}
	if root, err = filepath.Abs(root); err != nil {
		return err
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(root, &fs); err != nil {
		return err
	}
	if _, ok := localFileSystems[fs.Type]; !ok {
		return fmt.Errorf("%s is on a file system type 0x%x the daemon does not watch (ext4, xfs, btrfs and tmpfs only)", root, fs.Type)
	}
	o.Root = root
	o.Idle = cmpDuration(o.Idle, DefaultIdle)
	if o.MaxWatches <= 0 {
		o.MaxWatches = DefaultMaxWatches
	}
	if o.Log == nil {
		o.Log = io.Discard
	}
	if o.uid == 0 {
		o.uid = os.Getuid()
	}
	sock, err := SocketPath(o.Environ, root, o.Version)
	if err != nil {
		return err
	}
	if err := makePrivateDir(filepath.Dir(sock)); err != nil {
		return err
	}
	lock, err := lockTree(sock, o.Version)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := clearStale(sock, o.Version); err != nil {
		return err
	}
	w, err := newWatcher(root, o.MaxWatches, o.Now)
	if err != nil {
		return err
	}
	defer w.close()
	w.quiet = cmpDuration(o.Quiet, quietFor)
	s := &server{o: o, w: w, sock: sock, exe: Executable(o.Version), done: make(chan struct{})}
	if s.lfd, err = listen(sock); err != nil {
		return err
	}
	var bound syscall.Stat_t
	if err := syscall.Lstat(sock, &bound); err != nil {
		_ = syscall.Close(s.lfd)
		return err
	}
	defer removeOwn(sock, bound)
	s.idle = time.AfterFunc(o.Idle, s.stop)
	defer s.idle.Stop()
	go s.background()
	go func() {
		select {
		case <-ctx.Done():
			s.stop()
		case <-s.done:
		}
	}()
	fmt.Fprintf(o.Log, "shinsoku daemon: watching %s (%d folders), socket %s\n", root, len(w.wds), sock)
	if o.ready != nil {
		o.ready(s)
	}
	s.accept()
	return nil
}

func cmpDuration(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

func makePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := privateDir(dir); err != nil {
		return fmt.Errorf("%s: %w (it must be a folder of mode 0700 owned by uid %d)", dir, err, os.Getuid())
	}
	return nil
}

func lockTree(sock, version string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Clean(sock+".lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, err
		}
		if _, err := call(sock, opStatus, Executable(version)); err == nil {
			return nil, fmt.Errorf("a daemon already answers on %s (stop it: shinsoku daemon stop)", sock)
		}
		return nil, fmt.Errorf("a daemon of this tree holds %s.lock but does not answer on %s (stop it: shinsoku daemon stop, or end its process)", sock, sock)
	}
	return f, nil
}

func removeOwn(sock string, bound syscall.Stat_t) {
	var now syscall.Stat_t
	if syscall.Lstat(sock, &now) == nil && now.Dev == bound.Dev && now.Ino == bound.Ino {
		_ = os.Remove(sock)
	}
}

func clearStale(sock, version string) error {
	var st syscall.Stat_t
	if err := syscall.Lstat(sock, &st); errors.Is(err, syscall.ENOENT) {
		return nil
	}
	if err := privateSocket(sock); err != nil {
		return fmt.Errorf("%s: %w", sock, err)
	}
	if _, err := call(sock, opStatus, Executable(version)); err == nil {
		return fmt.Errorf("a daemon already answers on %s (stop it: shinsoku daemon stop)", sock)
	}
	return os.Remove(sock)
}

func listen(sock string) (int, error) {
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	name, release, err := sockAddr(sock)
	if err != nil {
		_ = syscall.Close(fd)
		return -1, err
	}
	defer release()
	old := syscall.Umask(0o177)
	err = syscall.Bind(fd, &syscall.SockaddrUnix{Name: name})
	syscall.Umask(old)
	if err == nil {
		err = os.Chmod(sock, 0o600)
	}
	if err == nil {
		err = syscall.Listen(fd, 64)
	}
	if err != nil {
		_ = syscall.Close(fd)
		return -1, err
	}
	return fd, nil
}

func (s *server) stop() {
	s.stopMu.Do(func() {
		close(s.done)
		_ = syscall.Shutdown(s.lfd, syscall.SHUT_RDWR)
	})
}

func (s *server) accept() {
	defer syscall.Close(s.lfd)
	for {
		cfd, _, err := syscall.Accept4(s.lfd, syscall.SOCK_CLOEXEC)
		select {
		case <-s.done:
			if err == nil {
				_ = syscall.Close(cfd)
			}
			return
		default:
		}
		if err == syscall.EINTR || err == syscall.ECONNABORTED {
			continue
		}
		if err != nil {
			s.stop()
			return
		}
		s.idle.Reset(s.o.Idle)
		go s.handle(cfd)
	}
}

func (s *server) handle(fd int) {
	defer syscall.Close(fd)
	tv := syscall.NsecToTimeval(time.Second.Nanoseconds())
	_ = syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv)
	_ = syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_SNDTIMEO, &tv)
	cred, err := syscall.GetsockoptUcred(fd, syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	if err != nil || int(cred.Uid) != s.o.uid {
		return
	}
	req := make([]byte, requestLen)
	if readFull(fd, req) != nil || string(req[:4]) != magic || req[4] != protocol {
		return
	}
	switch req[5] {
	case opToken:
		a := Answer{Reason: "another shinsoku build answers here"}
		if bytes.Equal(req[6:], s.exe[:]) {
			a = s.w.answer()
		}
		_ = writeAll(fd, encodeAnswer(a))
	case opStatus:
		t, n, state := s.w.status()
		b, _ := json.Marshal(Status{PID: os.Getpid(), Root: s.o.Root, Version: s.o.Version, Epoch: t.Epoch, Gen: t.Gen, Watches: n, State: state})
		_ = writeAll(fd, b)
	case opStop:
		_ = writeAll(fd, []byte("stopping"))
		s.stop()
	}
}

func (s *server) background() {
	ep, err := syscall.EpollCreate1(syscall.EPOLL_CLOEXEC)
	if err != nil {
		return
	}
	defer syscall.Close(ep)
	register := func(fd int) {
		if fd < 0 || fd > math.MaxInt32 {
			return
		}
		_ = syscall.EpollCtl(ep, syscall.EPOLL_CTL_ADD, fd, &syscall.EpollEvent{Events: syscall.EPOLLIN, Fd: int32(fd)})
	}
	s.w.mu.Lock()
	s.w.onRewatch = register
	if s.w.fd >= 0 {
		register(s.w.fd)
	}
	s.w.mu.Unlock()
	events := make([]syscall.EpollEvent, 1)
	for {
		select {
		case <-s.done:
			return
		default:
		}
		n, err := syscall.EpollWait(ep, events, 1000)
		if err != nil && err != syscall.EINTR {
			return
		}
		if n == 0 {
			continue
		}
		s.w.mu.Lock()
		paused := s.w.paused
		if !paused {
			s.w.drain()
		}
		s.w.mu.Unlock()
		if paused {
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// Stop asks the daemon of sock to exit.
func Stop(sock, version string) error {
	_, err := call(sock, opStop, Executable(version))
	return err
}

// Held reports whether a live daemon holds the lock of sock; it is false once that daemon has exited.
func Held(sock string) bool {
	f, err := os.OpenFile(filepath.Clean(sock+".lock"), os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.Is(err, syscall.EWOULDBLOCK)
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}

// Query returns the status of the daemon of sock.
func Query(sock, version string) (Status, error) {
	b, err := call(sock, opStatus, Executable(version))
	if err != nil {
		return Status{}, err
	}
	var st Status
	return st, json.Unmarshal(b, &st)
}
