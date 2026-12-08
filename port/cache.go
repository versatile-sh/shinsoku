package port

import (
	"errors"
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

// CacheEntry is the stored result of one passing step: where it came from and the end of its log.
type CacheEntry struct {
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
