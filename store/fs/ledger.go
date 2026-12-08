package fs

import "github.com/versatile-sh/shinsoku/schema"

// CacheLedger keeps the cache checks of a project, one JSON line each, at Path, normally .shinsoku/cache/ledger.jsonl.
type CacheLedger struct {
	Path string
}

// Append adds the checks of one run, one line each, in a single write to a file opened for appending.
func (l CacheLedger) Append(checks []schema.CacheCheck) error {
	return appendLines(l.Path, checks...)
}

// Load returns every check in file order, none when the ledger does not exist yet.
func (l CacheLedger) Load() ([]schema.CacheCheck, error) {
	return loadLines[schema.CacheCheck](l.Path)
}
