package daemon

import (
	"io"
	"syscall"
	"unsafe"

	"github.com/versatile-sh/shinsoku/port"
)

// Session is one run's view of the daemon: the token it got before reading anything, and the key of its replay record.
type Session struct {
	root    string
	sock    string
	version string
	key     string
	now     port.Clock
	first   Answer
}

// Open asks the daemon of the current folder for its token before a run reads the tree; nil when the command is not
// run, the daemon is off or none answers.
func Open(args, environ []string, version string, now port.Clock) *Session {
	if now == nil || len(args) == 0 || args[0] != "run" || !Enabled(environ) {
		return nil
	}
	dir, err := syscall.Getwd()
	if err != nil {
		return nil
	}
	return open(dir, args, environ, version, now, [3]bool{isTerminal(0), isTerminal(1), isTerminal(2)})
}

// OpenIn is Open for a run started in dir whose stdin, stdout and stderr are not terminals.
func OpenIn(dir string, args, environ []string, version string, now port.Clock) *Session {
	if now == nil || len(args) == 0 || args[0] != "run" || !Enabled(environ) {
		return nil
	}
	return open(dir, args, environ, version, now, [3]bool{})
}

func open(dir string, args, environ []string, version string, now port.Clock, ttys [3]bool) *Session {
	sock, err := SocketPath(environ, dir, version)
	if err != nil {
		return nil
	}
	exe := Executable(version)
	b, err := call(sock, opToken, exe)
	if err != nil {
		return nil
	}
	a, ok := decodeAnswer(b)
	if !ok || !a.Known {
		return nil
	}
	return &Session{root: dir, sock: sock, version: version, now: now, key: Key(exe, dir, args, environ, ttys), first: a}
}

func isTerminal(fd uintptr) bool {
	var t syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCGETS, uintptr(unsafe.Pointer(&t)))
	return errno == 0
}

// Root is the folder the run started in, which the daemon watches.
func (s *Session) Root() string {
	if s == nil {
		return ""
	}
	return s.root
}

// Quiet reports whether the tree was still long enough when the run began for it to keep a replay record.
func (s *Session) Quiet() bool { return s != nil && s.first.Quiet }

// Replay serves the run from its record when the tree, the files outside it and the ledger are as the record saw them.
func (s *Session) Replay(stdout io.Writer) (int, bool) {
	if s == nil {
		return 0, false
	}
	path := RecordPath(s.root, s.key)
	r, err := readRecord(path)
	if err != nil || r.Token != s.first.Token {
		return 0, false
	}
	end, ok := r.fresh(path)
	if !ok {
		return 0, false
	}
	code, err := r.replay(path, s.root, end, s.now, stdout)
	if err != nil {
		return 0, false
	}
	return code, true
}

// Keep stores r as the replay record when the tree did not change from before the run read it until now.
func (s *Session) Keep(r Record) bool {
	if s == nil || !s.first.Quiet {
		return false
	}
	b, err := call(s.sock, opToken, Executable(s.version))
	if err != nil {
		return false
	}
	a, ok := decodeAnswer(b)
	if !ok || !a.Known || a.Token != s.first.Token {
		return false
	}
	r.Schema, r.Token = recordSchema, s.first.Token
	return writeRecord(RecordPath(s.root, s.key), r, true) == nil
}
