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
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

const (
	// LogBlob is the name of the log of a step among the blobs of its artifact.
	LogBlob   = "log"
	entryName = ".shinsoku/entry.json"
	logName   = ".shinsoku/log"
	maxEntry  = 8 << 20
	remoteRun = "remote"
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

// Tier asks the remote for a key Local lacks and uploads what it stores; downloads are unpacked in Scratch (the temp folder when
// empty) within Limit bytes (MaxArtifact when zero), dated by Now. The first request failure, kept for Drain, ends remote use.
type Tier struct {
	Context   func() context.Context
	Now       func() time.Time
	Scratch   string
	Local     Local
	Client    *Client
	LocalRead bool
	Read      bool
	Write     bool
	Limit     int64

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
	if t.Scratch != "" {
		if err := os.MkdirAll(t.Scratch, 0o750); err != nil {
			t.fail("read", err, false)
			return port.CacheEntry{}, false, nil
		}
	}
	dir, err := os.MkdirTemp(t.Scratch, "fetch-*")
	if err != nil {
		t.fail("read", err, false)
		return port.CacheEntry{}, false, nil
	}
	defer os.RemoveAll(dir)
	body, err := os.CreateTemp(dir, "artifact-*")
	if err != nil {
		t.fail("read", err, false)
		return port.CacheEntry{}, false, nil
	}
	defer body.Close()
	found, err := t.Client.Fetch(t.Context(), Hash(key), body)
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
	e, err := t.install(key, body, dir)
	if err != nil {
		t.fail("artifact", err, false)
		return port.CacheEntry{}, false, nil
	}
	return e, true, nil
}

func (t *Tier) install(key string, body io.ReadSeeker, dir string) (port.CacheEntry, error) {
	if _, err := body.Seek(0, io.SeekStart); err != nil {
		return port.CacheEntry{}, err
	}
	limit := t.Limit
	if limit <= 0 {
		limit = MaxArtifact
	}
	var e port.CacheEntry
	var want map[string]bool
	paths := map[string]string{}
	err := Each(body, limit, func(name string, _ int64, data io.Reader) error {
		if want == nil {
			if name != entryName {
				return errors.New("the archive does not start with a shinsoku entry")
			}
			raw, err := io.ReadAll(io.LimitReader(data, maxEntry+1))
			if err != nil {
				return err
			}
			if len(raw) > maxEntry {
				return errors.New("the shinsoku entry of the archive is too large")
			}
			if e, err = t.entry(key, raw); err != nil {
				return err
			}
			want = map[string]bool{logName: e.HasLog}
			for _, f := range e.Files {
				want[f.Path] = true
			}
			return nil
		}
		if !want[name] {
			return nil
		}
		if paths[name] != "" {
			return fmt.Errorf("the archive holds %s twice", name)
		}
		p, err := writeFile(dir, data)
		paths[name] = p
		return err
	})
	if err == nil && want == nil {
		err = errors.New("the archive does not start with a shinsoku entry")
	}
	if err != nil {
		return port.CacheEntry{}, err
	}
	var blobs []port.Blob
	var digests []string
	add := func(blob, member, digest string) error {
		p, ok := paths[member]
		if !ok {
			return fmt.Errorf("the archive lacks %s", member)
		}
		blobs = append(blobs, port.Blob{Name: blob, Path: p})
		digests = append(digests, digest)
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
	got, err := t.Local.Stage(key, token, blobs)
	if err != nil {
		return port.CacheEntry{}, err
	}
	for i, d := range got {
		if digests[i] != "" && d != digests[i] {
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

func writeFile(dir string, data io.Reader) (string, error) {
	out, err := os.CreateTemp(dir, "member-*")
	if err != nil {
		return "", err
	}
	_, cerr := io.Copy(out, data)
	return out.Name(), errors.Join(cerr, out.Close())
}

func (t *Tier) entry(key string, data []byte) (port.CacheEntry, error) {
	var e port.CacheEntry
	if err := json.Unmarshal(data, &e); err != nil || e.Key != key {
		return port.CacheEntry{}, errors.New("the entry in the archive is not the one asked for")
	}
	if e.Status != schema.StatusPassed || e.ExitCode != 0 {
		return port.CacheEntry{}, errors.New("the entry in the archive is not a passing result")
	}
	seen := map[string]bool{}
	for _, f := range e.Files {
		if f.Mode&^0o777 != 0 || seen[f.Path] {
			return port.CacheEntry{}, fmt.Errorf("the entry in the archive lists %q with a special mode or twice", f.Path)
		}
		seen[f.Path] = true
	}
	e.Version, e.Remote, e.Signed = port.CacheEntryVersion, true, len(t.Client.SignKey) > 0
	e.Run, e.RunDir, e.Commit, e.Tree, e.Time = remoteRun, "", "", "", time.Time{}
	if t.Now != nil {
		e.Time = t.Now().UTC()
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
	e.Key, e.Remote, e.Signed = key, false, false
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
