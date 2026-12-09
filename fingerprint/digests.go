package fingerprint

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	iofs "io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Digests is the file digests one run leaves for the next, each with the stat it was read under; a digest is reused only
// when the file's stat is identical and was already older than the 2 second racy margin when it was read.
type Digests struct {
	path    string
	root    string
	mu      sync.Mutex
	entries map[string]stored
	stale   map[string]bool
	dirty   bool
}

type stamp struct {
	dev, ino, mode uint64
	size           int64
	mtime, ctime   int64
}

type stored struct {
	at     stamp
	digest string
}

const (
	digestsMagic = "shinsoku-digests\x00\x01"
	maxDigests   = 1 << 16
)

// OpenDigests reads the digests kept at path for the project at root; a missing, corrupt or foreign file yields an empty set.
func OpenDigests(path, root string) *Digests {
	d := &Digests{path: path, root: root, entries: map[string]stored{}, stale: map[string]bool{}}
	data, err := os.ReadFile(filepath.Clean(path))
	if err == nil {
		if entries, ok := decodeDigests(data, root); ok {
			d.entries = entries
		}
	}
	return d
}

func (d *Digests) lookup(key string, at stamp) (string, bool) {
	if d == nil {
		return "", false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	e, ok := d.entries[key]
	if ok && e.at == at {
		return e.digest, true
	}
	if ok {
		d.stale[key] = true
	}
	return "", false
}

// Cached returns the digest of the regular file abs that compute produces, reusing the one kept for the same stat, and keeps
// a computed one for the next run unless the file changed within the racy margin before start.
func (d *Digests) Cached(abs string, info iofs.FileInfo, start time.Time, compute func() (string, error)) (string, error) {
	at, ok := stampOf(abs, info)
	if !ok || d == nil {
		return compute()
	}
	if digest, hit := d.lookup(abs, at); hit {
		return digest, nil
	}
	digest, err := compute()
	if err == nil {
		d.keep(abs, at, digest, start)
	}
	return digest, err
}

func (d *Digests) keep(key string, at stamp, digest string, start time.Time) {
	limit := start.Add(-racyMargin).UnixNano()
	if d == nil || at.mtime >= limit || at.ctime >= limit {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if e, ok := d.entries[key]; ok && e.at == at && e.digest == digest {
		return
	}
	d.entries[key] = stored{at: at, digest: digest}
	delete(d.stale, key)
	d.dirty = true
}

// Save writes the digests back when this run added or replaced one, through a temporary file renamed over the old one.
func (d *Digests) Save() error {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.dirty && len(d.stale) == 0 {
		return nil
	}
	for k := range d.stale {
		delete(d.entries, k)
	}
	if len(d.entries) > maxDigests {
		d.entries = map[string]stored{}
	}
	data := encodeDigests(d.entries, d.root)
	if err := os.MkdirAll(filepath.Dir(d.path), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(d.path), ".digests-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), d.path)
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
		return werr
	}
	d.dirty, d.stale = false, map[string]bool{}
	return nil
}

func encodeDigests(entries map[string]stored, root string) []byte {
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	b := make([]byte, 0, len(digestsMagic)+len(root)+len(keys)*160)
	b = append(b, digestsMagic...)
	b = binary.AppendUvarint(b, uint64(len(root)))
	b = append(b, root...)
	b = binary.AppendUvarint(b, uint64(len(keys)))
	for _, k := range keys {
		e := entries[k]
		b = binary.AppendUvarint(b, uint64(len(k)))
		b = append(b, k...)
		b = binary.AppendUvarint(b, uint64(len(e.digest)))
		b = append(b, e.digest...)
		for _, v := range []uint64{e.at.dev, e.at.ino, e.at.mode} {
			b = binary.AppendUvarint(b, v)
		}
		for _, v := range []int64{e.at.size, e.at.mtime, e.at.ctime} {
			b = binary.AppendVarint(b, v)
		}
	}
	sum := sha256.Sum256(b)
	return append(b, sum[:]...)
}

func decodeDigests(data []byte, root string) (map[string]stored, bool) {
	if len(data) < len(digestsMagic)+sha256.Size || !bytes.HasPrefix(data, []byte(digestsMagic)) {
		return nil, false
	}
	body, sum := data[:len(data)-sha256.Size], data[len(data)-sha256.Size:]
	if want := sha256.Sum256(body); !bytes.Equal(want[:], sum) {
		return nil, false
	}
	r := reader{b: body[len(digestsMagic):]}
	if string(r.bytes()) != root {
		return nil, false
	}
	n := r.uvarint()
	if r.bad || n > maxDigests {
		return nil, false
	}
	out := make(map[string]stored, n)
	for range n {
		k := string(r.bytes())
		digest := string(r.bytes())
		at := stamp{dev: r.uvarint(), ino: r.uvarint(), mode: r.uvarint(), size: r.varint(), mtime: r.varint(), ctime: r.varint()}
		if r.bad {
			return nil, false
		}
		out[k] = stored{digest: digest, at: at}
	}
	return out, !r.bad && len(r.b) == 0
}

type reader struct {
	b   []byte
	bad bool
}

func (r *reader) uvarint() uint64 {
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		r.bad = true
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *reader) bytes() []byte {
	n := r.uvarint()
	if r.bad || n > uint64(len(r.b)) {
		r.bad = true
		return nil
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}

func (r *reader) varint() int64 {
	v, n := binary.Varint(r.b)
	if n <= 0 {
		r.bad = true
		return 0
	}
	r.b = r.b[n:]
	return v
}
