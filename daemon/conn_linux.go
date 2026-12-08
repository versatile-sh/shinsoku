package daemon

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

const answerTimeout = 250 * time.Millisecond

var errUnsafe = errors.New("the socket folder is not private to this user")

// Executable is the identity of the running binary: version, device, inode, size and modification time.
func Executable(version string) [sha256.Size]byte {
	var st syscall.Stat_t
	if err := syscall.Stat("/proc/self/exe", &st); err != nil {
		return sha256.Sum256([]byte("unknown\x00" + version + "\x00" + strconv.Itoa(os.Getpid())))
	}
	return sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%d\x00%d\x00%d.%d", version, st.Dev, st.Ino, st.Size, st.Mtim.Sec, st.Mtim.Nsec))
}

func privateDir(dir string) error {
	var st syscall.Stat_t
	if err := syscall.Lstat(dir, &st); err != nil {
		return err
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFDIR || int(st.Uid) != os.Getuid() || st.Mode&0o077 != 0 {
		return errUnsafe
	}
	return nil
}

func privateSocket(path string) error {
	var st syscall.Stat_t
	if err := syscall.Lstat(path, &st); err != nil {
		return err
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFSOCK || int(st.Uid) != os.Getuid() || st.Mode&0o077 != 0 {
		return errUnsafe
	}
	return nil
}

func call(sock string, op byte, exe [sha256.Size]byte) ([]byte, error) {
	if err := privateDir(filepath.Dir(sock)); err != nil {
		return nil, err
	}
	if err := privateSocket(sock); err != nil {
		return nil, err
	}
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(fd)
	tv := syscall.NsecToTimeval(answerTimeout.Nanoseconds())
	_ = syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv)
	_ = syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_SNDTIMEO, &tv)
	name, release, err := sockAddr(sock)
	if err != nil {
		return nil, err
	}
	defer release()
	if err := syscall.Connect(fd, &syscall.SockaddrUnix{Name: name}); err != nil {
		return nil, err
	}
	if err := samePeer(fd); err != nil {
		return nil, err
	}
	if err := writeAll(fd, request(op, exe)); err != nil {
		return nil, err
	}
	return readAll(fd, 1<<16)
}

const maxSockPath = 100

func sockAddr(sock string) (string, func(), error) {
	if len(sock) <= maxSockPath {
		return sock, func() {}, nil
	}
	dir, err := syscall.Open(filepath.Dir(sock), syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return "", nil, err
	}
	return fmt.Sprintf("/proc/self/fd/%d/%s", dir, filepath.Base(sock)), func() { _ = syscall.Close(dir) }, nil
}

func samePeer(fd int) error {
	cred, err := syscall.GetsockoptUcred(fd, syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	if err != nil {
		return err
	}
	if int(cred.Uid) != os.Getuid() {
		return fmt.Errorf("the peer runs as uid %d", cred.Uid)
	}
	return nil
}

func writeAll(fd int, b []byte) error {
	for len(b) > 0 {
		n, err := syscall.Write(fd, b)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

func readAll(fd, limit int) ([]byte, error) {
	var out []byte
	buf := make([]byte, 512)
	for {
		n, err := syscall.Read(fd, buf)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return out, nil
		}
		out = append(out, buf[:n]...)
		if len(out) > limit {
			return nil, errors.New("the answer is too long")
		}
	}
}

func readFull(fd int, b []byte) error {
	for got := 0; got < len(b); {
		n, err := syscall.Read(fd, b[got:])
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return errors.New("short request")
		}
		got += n
	}
	return nil
}

// Ask returns the daemon's answer for the tree it watches; any error is an unknown answer.
func Ask(sock, version string) Answer {
	b, err := call(sock, opToken, Executable(version))
	if err != nil {
		return Answer{Reason: err.Error()}
	}
	a, ok := decodeAnswer(b)
	if !ok {
		return Answer{Reason: "a short answer"}
	}
	return a
}
