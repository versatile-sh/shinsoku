package port

import (
	"errors"
	"io"
	"time"

	"github.com/versatile-sh/shinsoku/schema"
)

// ErrCorrupt is returned by a Cache whose stored entry cannot be read; the caller treats it as a miss and warns.
var ErrCorrupt = errors.New("corrupt cache entry")

// CacheConfig is the gate-level cache: agreements before a hit is used, the store, the variables left out of every key, the entry folder,
// and the age and size limits that evict after a write (zero is off); nil means caching is off.
type CacheConfig struct {
	Agreements int
	Store      string
	IgnoreEnv  []string
	Dir        string
	MaxAge     time.Duration
	MaxSize    int64
}

// CacheEntryVersion is the Version of an entry this build writes; an entry with another version is a miss.
const CacheEntryVersion = 2

// CacheEntry is the stored result of one passing step: where it came from and the end of its log. Remote marks an entry
// fetched from a remote cache, and SignedBy names the signing key its artifact was verified with.
type CacheEntry struct {
	Version  int           `json:"version,omitempty"`
	Key      string        `json:"key"`
	Step     string        `json:"step"`
	Part     string        `json:"part"`
	Status   schema.Status `json:"status"`
	ExitCode int           `json:"exit_code"`
	WallMS   int64         `json:"wall_ms"`
	Run      string        `json:"run"`
	RunDir   string        `json:"run_dir"`
	Commit   string        `json:"commit"`
	Tree     string        `json:"tree"`
	Time     time.Time     `json:"time"`
	LogTail  []string      `json:"log_tail,omitempty"`
	HasLog   bool          `json:"has_log,omitempty"`
	Files    []OutputFile  `json:"files,omitempty"`
	Restores bool          `json:"restores,omitempty"`
	Remote   bool          `json:"remote,omitempty"`
	SignedBy string        `json:"signed_by,omitempty"`
}

// TrustedUnder reports whether e may be used when keyID names the current signing key: a local entry always, a remote one
// only when it was verified with that key.
func (e CacheEntry) TrustedUnder(keyID string) bool {
	return !e.Remote || (e.SignedBy != "" && e.SignedBy == keyID)
}

// OutputFile is one file of a step's declared outputs kept beside its entry: its path under the project, the digest of its content and its mode.
type OutputFile struct {
	Path   string `json:"path"`
	Digest string `json:"digest"`
	Mode   uint32 `json:"mode"`
}

// Blob is a file copied into the artifact of a key under Name; a Tail above zero keeps only that many last bytes.
type Blob struct {
	Name string
	Path string
	Tail int64
}

// Artifacts is a Cache that also keeps blobs beside an entry. Stage copies them under a token and returns their digests,
// Commit makes the staged set the key's artifact, Drop discards it, and Open reads one blob of the committed set.
type Artifacts interface {
	Stage(key, token string, blobs []Blob) ([]string, error)
	Commit(key, token string) error
	Drop(key, token string)
	Open(key, name string) (io.ReadCloser, error)
}

// CacheItem is one stored entry as a listing sees it: its key, its step and its size on the store.
type CacheItem struct {
	Key   string
	Step  string
	Bytes int64
	Time  time.Time
}

// Cache keeps step results by key. Get answers false for a missing key and an error wrapping ErrCorrupt for an
// unreadable one; Delete answers whether the key was there; Put replaces an entry atomically.
type Cache interface {
	Get(key string) (CacheEntry, bool, error)
	Put(key string, e CacheEntry) error
	Delete(key string) (bool, error)
	List() ([]CacheItem, error)
}
