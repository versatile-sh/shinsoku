package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/versatile-sh/shinsoku/port"
)

const (
	// LogBlob is the name of the log of a step among the blobs of its artifact.
	LogBlob   = "log"
	entryName = ".shinsoku/entry.json"
	logName   = ".shinsoku/log"
	maxEntry  = 8 << 20
)

// BlobName is the name of output file i among the blobs of an artifact.
func BlobName(i int) string { return "f" + strconv.Itoa(i) }

// Local is the store a Tier stages through: a cache that also keeps blobs.
type Local interface {
	port.Cache
	port.Artifacts
}

// Hash is the remote name of a cache key: it also covers the operating system and architecture, so a Linux artifact is never
// served to another platform.
func Hash(key string) string {
	sum := sha256.Sum256([]byte("shinsoku-remote:v1\x00" + runtime.GOOS + "\x00" + runtime.GOARCH + "\x00" + key))
	return hex.EncodeToString(sum[:])
}

// Tier is a cache that asks the remote for a key Local lacks and uploads what it stores; remote artifacts pass through Local.
// Context supplies the context of each request; the first failure is kept for Drain and ends remote use for the run.
type Tier struct {
	Context   func() context.Context
	Local     Local
	Client    *Client
	LocalRead bool
	Read      bool
	Write     bool

	mu    sync.Mutex
	off   bool
	notes []string
}

func (t *Tier) active() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.off
}

func (t *Tier) fail(what string, err error, stop bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.off {
		return
	}
	if stop {
		t.off = true
	}
	tail := "; this run goes on with the local cache"
	if !stop {
		tail = "; it is treated as a miss"
	}
	t.notes = append(t.notes, fmt.Sprintf("cache    remote %s failed: %v%s\n", what, err, tail))
}

// Drain returns the warnings kept since the last call, for the goroutine that owns the run output to print.
func (t *Tier) Drain() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := strings.Join(t.notes, "")
	t.notes = nil
	return out
}

// Get answers from Local first and asks the remote cache only for a key Local does not hold.
func (t *Tier) Get(key string) (port.CacheEntry, bool, error) {
	if t.LocalRead {
		e, hit, err := t.Local.Get(key)
		if hit || err != nil {
			return e, hit, err
		}
	}
	if !t.Read || !t.active() {
		return port.CacheEntry{}, false, nil
	}
	return t.fetch(key)
}

func (t *Tier) fetch(key string) (port.CacheEntry, bool, error) {
	body, found, err := t.Client.Get(t.Context(), Hash(key))
	switch {
	case errors.Is(err, ErrSignature):
		t.fail("read", err, false)
		return port.CacheEntry{}, false, nil
	case err != nil:
		t.fail("read", err, true)
		return port.CacheEntry{}, false, nil
	case !found:
		return port.CacheEntry{}, false, nil
	}
	e, err := t.install(key, body)
	if err != nil {
		t.fail("artifact", err, false)
		return port.CacheEntry{}, false, nil
	}
	return e, true, nil
}

func (t *Tier) install(key string, body []byte) (port.CacheEntry, error) {
	members, err := Unpack(body)
	if err != nil {
		return port.CacheEntry{}, err
	}
	if len(members) == 0 || members[0].Name != entryName || len(members[0].Data) > maxEntry {
		return port.CacheEntry{}, errors.New("the archive does not start with a shinsoku entry")
	}
	var e port.CacheEntry
	if err := json.Unmarshal(members[0].Data, &e); err != nil || e.Key != key {
		return port.CacheEntry{}, errors.New("the entry in the archive is not the one asked for")
	}
	byName := map[string][]byte{}
	for _, m := range members[1:] {
		byName[m.Name] = m.Data
	}
	dir, err := os.MkdirTemp("", "shinsoku-remote-*")
	if err != nil {
		return port.CacheEntry{}, err
	}
	defer os.RemoveAll(dir)
	var blobs []port.Blob
	var want []string
	add := func(blob, member, digest string) error {
		data, ok := byName[member]
		if !ok {
			return fmt.Errorf("the archive lacks %s", member)
		}
		p := filepath.Join(dir, blob)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			return err
		}
		blobs = append(blobs, port.Blob{Name: blob, Path: p})
		want = append(want, digest)
		return nil
	}
	if e.HasLog {
		if err := add(LogBlob, logName, ""); err != nil {
			return port.CacheEntry{}, err
		}
	}
	for i, f := range e.Files {
		if err := add(BlobName(i), f.Path, f.Digest); err != nil {
			return port.CacheEntry{}, err
		}
	}
	token := "remote/" + key
	digests, err := t.Local.Stage(key, token, blobs)
	if err != nil {
		return port.CacheEntry{}, err
	}
	for i, d := range digests {
		if want[i] != "" && d != want[i] {
			t.Local.Drop(key, token)
			return port.CacheEntry{}, fmt.Errorf("%s does not match its digest", blobs[i].Name)
		}
	}
	if err := t.Local.Commit(key, token); err != nil {
		t.Local.Drop(key, token)
		return port.CacheEntry{}, err
	}
	if err := t.Local.Put(key, e); err != nil {
		return port.CacheEntry{}, err
	}
	return e, nil
}

// Put stores e locally and then uploads it, with its log and output files, when the tier may write.
func (t *Tier) Put(key string, e port.CacheEntry) error {
	if err := t.Local.Put(key, e); err != nil {
		return err
	}
	if t.Write && t.active() {
		if err := t.upload(key, e); err != nil {
			t.fail("write", err, true)
		}
	}
	return nil
}

func (t *Tier) upload(key string, e port.CacheEntry) error {
	e.Key = key
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	members := []Member{{Name: entryName, Mode: 0o644, Data: data}}
	read := func(blob string) ([]byte, error) {
		in, err := t.Local.Open(key, blob)
		if err != nil {
			return nil, err
		}
		defer in.Close()
		return io.ReadAll(io.LimitReader(in, MaxArtifact+1))
	}
	if e.HasLog {
		b, err := read(LogBlob)
		if err != nil {
			return err
		}
		members = append(members, Member{Name: logName, Mode: 0o644, Data: b})
	}
	for i, f := range e.Files {
		b, err := read(BlobName(i))
		if err != nil {
			return err
		}
		members = append(members, Member{Name: f.Path, Mode: int64(f.Mode), Data: b})
	}
	body, err := Pack(members)
	if err != nil {
		return err
	}
	return t.Client.Put(t.Context(), Hash(key), body, e.WallMS)
}

// Delete removes key from Local only.
func (t *Tier) Delete(key string) (bool, error) { return t.Local.Delete(key) }

// List lists Local.
func (t *Tier) List() ([]port.CacheItem, error) { return t.Local.List() }

// Stage delegates to Local.
func (t *Tier) Stage(key, token string, blobs []port.Blob) ([]string, error) {
	return t.Local.Stage(key, token, blobs)
}

// Commit delegates to Local.
func (t *Tier) Commit(key, token string) error { return t.Local.Commit(key, token) }

// Drop delegates to Local.
func (t *Tier) Drop(key, token string) { t.Local.Drop(key, token) }

// Open delegates to Local.
func (t *Tier) Open(key, name string) (io.ReadCloser, error) { return t.Local.Open(key, name) }
