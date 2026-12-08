package schema

import "time"

// The cache decisions for one step: no key, no entry, an entry checked against a real run, an entry a running
// dependent overruled, an entry used instead of running, a run that only writes, or a key made only when it starts.
const (
	CacheUncacheable = "uncacheable"
	CacheAbsent      = "absent"
	CacheShadow      = "shadow"
	CacheProducer    = "producer"
	CacheServed      = "served"
	CacheWriteOnly   = "write-only"
	CacheDeferred    = "deferred"
)

// The cache modes of a run: read and write by default, or only write the passing steps with --force.
// Verdicts of a cache check: the real run agreed, missed, disagreed once and not again, or proved nothing.
const (
	CacheReadWrite = "read-write"
	CacheRead      = "read-only"
	CacheWrite     = "write-only"

	VerdictAgree    = "agree"
	VerdictMiss     = "miss"
	VerdictDiffer   = "differ"
	VerdictFlaky    = "flaky"
	VerdictUnproven = "unproven"
)

// StepCache is what the cache did for one step: its key, the decision and why, the run and commit a used or
// checked entry came from, the step's cache streak, the verdict of a check and whether its result was stored.
type StepCache struct {
	Key      string `json:"key,omitempty"`
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
	From     string `json:"from,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Streak   int    `json:"streak"`
	Verdict  string `json:"verdict,omitempty"`
	Stored   bool   `json:"stored,omitempty"`
}

// RunCache is how a run used the cache: its mode, the agreements a hit needs, how many results it stored and, when it
// stored none of them, why.
type RunCache struct {
	Mode       string `json:"mode"`
	Agreements int    `json:"agreements"`
	Stored     int    `json:"stored"`
	NotStored  string `json:"not_stored,omitempty"`
}

// CacheStep is the cache decision of one step as shinsoku run --dry shows it.
type CacheStep struct {
	ID string `json:"id"`
	StepCache
	Trusted bool `json:"trusted"`
}

// CachePlan is what shinsoku run --dry shows of the cache: the mode, the agreements a hit needs and every step's decision.
type CachePlan struct {
	Mode       string      `json:"mode"`
	Agreements int         `json:"agreements"`
	Steps      []CacheStep `json:"steps"`
}

// CacheLedgerSchema is the version of a cache ledger line.
const CacheLedgerSchema = 1

// CacheCheck is one line of .shinsoku/cache/ledger.jsonl: what one run did with the entry of one step, keyed by the
// step definition, with the tree the run saw and the tree the entry came from.
type CacheCheck struct {
	Schema     int       `json:"schema"`
	Time       time.Time `json:"time"`
	Gate       string    `json:"gate"`
	Run        string    `json:"run"`
	Commit     string    `json:"commit"`
	Tree       string    `json:"tree"`
	Step       string    `json:"step"`
	Part       string    `json:"part"`
	Def        string    `json:"def"`
	Key        string    `json:"key"`
	Origin     string    `json:"origin,omitempty"`
	OriginTree string    `json:"origin_tree,omitempty"`
	Unverified bool      `json:"unverified,omitempty"`
	Verdict    string    `json:"verdict"`
	Reason     string    `json:"reason,omitempty"`
}
