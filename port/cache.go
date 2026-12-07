package port

import (
	"errors"
	"time"

	"github.com/versatile-sh/shinsoku/schema"
)

// ErrCorrupt is returned by a Cache whose stored entry cannot be read; the caller treats it as a miss and warns.
var ErrCorrupt = errors.New("corrupt cache entry")

// CacheConfig is the gate-level cache: the agreements a step's cache needs before a hit is used, the store's name
// and the inherited variables left out of every key; nil means caching is off.
type CacheConfig struct {
	Agreements int
	Store      string
	IgnoreEnv  []string
}

// CacheEntry is the stored result of one passing step or shard: where it came from, its test results, the raw
// results file its splitter reads back, and the end of its log.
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
	Splitter string        `json:"splitter,omitempty"`
	Tests    []TestResult  `json:"tests,omitempty"`
	Packages []TestResult  `json:"packages,omitempty"`
	Results  []byte        `json:"results,omitempty"`
	LogTail  []string      `json:"log_tail,omitempty"`
}

// CacheItem is one stored entry as a listing sees it: its key, its step and its size on the store.
type CacheItem struct {
	Key   string
	Step  string
	Bytes int64
}

// Cache keeps step results by key. Get answers false for a missing key and an error wrapping ErrCorrupt for an
// unreadable one; Delete answers whether the key was there; Put replaces an entry atomically.
type Cache interface {
	Get(key string) (CacheEntry, bool, error)
	Put(key string, e CacheEntry) error
	Delete(key string) (bool, error)
	List() ([]CacheItem, error)
}
