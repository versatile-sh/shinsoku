// Package daemon is the opt-in resident watcher of one project tree: it answers a token that changes with every change
// under the tree, so a run whose every step was served can replay its record without a scan.
package daemon

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	protocol   = 1
	opToken    = 1
	opStatus   = 2
	opStop     = 3
	magic      = "shkd"
	requestLen = 4 + 1 + 1 + sha256.Size
	quietFor   = 2 * time.Second
)

// ErrUnsupported is returned where the daemon cannot watch a tree; runs then scan as usual.
var ErrUnsupported = errors.New("the daemon watches trees on Linux only; runs scan the tree here")

// Token names one state of the watched tree: Epoch changes when the daemon starts or rewatches, Gen on every change.
type Token struct {
	Epoch uint64 `json:"epoch"`
	Gen   uint64 `json:"gen"`
}

// Answer is the daemon's reply to a token request: Known is false whenever the daemon is unsure, and Quiet is true
// when nothing changed in the last two seconds.
type Answer struct {
	Token  Token
	Known  bool
	Quiet  bool
	Reason string
}

// Status is what shinsoku daemon status prints.
type Status struct {
	PID     int    `json:"pid"`
	Root    string `json:"root"`
	Version string `json:"version"`
	Epoch   uint64 `json:"epoch"`
	Gen     uint64 `json:"gen"`
	Watches int    `json:"watches"`
	State   string `json:"state"`
}

// Enabled reports whether the daemon may be used: SHINSOKU_DAEMON=off turns it off, =on turns it on, and it is off
// by default when CI is set.
func Enabled(environ []string) bool {
	switch lookup(environ, "SHINSOKU_DAEMON") {
	case "off", "0", "false":
		return false
	case "on", "1", "true":
		return true
	}
	ci := lookup(environ, "CI")
	return ci == "" || ci == "false" || ci == "0"
}

// SocketDir is the private folder of the sockets: $XDG_RUNTIME_DIR/shinsoku, or shinsoku/run under the user cache.
func SocketDir(environ []string) (string, error) {
	if x := lookup(environ, "XDG_RUNTIME_DIR"); x != "" && filepath.IsAbs(x) {
		return filepath.Join(x, "shinsoku"), nil
	}
	dir := lookup(environ, "XDG_CACHE_HOME")
	if dir == "" || !filepath.IsAbs(dir) {
		home := lookup(environ, "HOME")
		if home == "" {
			return "", os.ErrNotExist
		}
		dir = filepath.Join(home, ".cache")
	}
	return filepath.Join(dir, "shinsoku", "run"), nil
}

// SocketPath is the socket of the daemon of root for this shinsoku version: one daemon per tree, user and version.
func SocketPath(environ []string, root, version string) (string, error) {
	dir, err := SocketDir(environ)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(root + "\x00" + version))
	return filepath.Join(dir, hex.EncodeToString(sum[:12])+".sock"), nil
}

// LogPath is the log of the daemon of root that shinsoku daemon start writes, next to its socket.
func LogPath(environ []string, root, version string) (string, error) {
	sock, err := SocketPath(environ, root, version)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(sock, ".sock") + ".log", nil
}

func lookup(environ []string, name string) string {
	for i := len(environ) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(environ[i], name+"="); ok {
			return v
		}
	}
	return ""
}

func request(op byte, exe [sha256.Size]byte) []byte {
	b := make([]byte, 0, requestLen)
	b = append(b, magic...)
	b = append(b, protocol, op)
	return append(b, exe[:]...)
}

func encodeAnswer(a Answer) []byte {
	b := make([]byte, 18, 18+len(a.Reason))
	if a.Known {
		b[0] = 1
	}
	if a.Quiet {
		b[1] = 1
	}
	binary.LittleEndian.PutUint64(b[2:], a.Token.Epoch)
	binary.LittleEndian.PutUint64(b[10:], a.Token.Gen)
	return append(b, a.Reason...)
}

func decodeAnswer(b []byte) (Answer, bool) {
	if len(b) < 18 {
		return Answer{}, false
	}
	a := Answer{Known: b[0] == 1, Quiet: b[1] == 1, Reason: string(b[18:])}
	a.Token.Epoch = binary.LittleEndian.Uint64(b[2:])
	a.Token.Gen = binary.LittleEndian.Uint64(b[10:])
	return a, true
}
