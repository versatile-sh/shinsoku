package schema

import "time"

// The decisions a selection takes for a step.
const (
	DecisionAffected   = "affected"
	DecisionNarrowed   = "narrowed"
	DecisionUnaffected = "unaffected"
	DecisionFull       = "full"
)

// Selection is how a run chose its steps from the files changed since a revision, written into report.json.
type Selection struct {
	Since       string          `json:"since"`
	Base        string          `json:"base,omitempty"`
	Changed     int             `json:"changed"`
	ChangedHash string          `json:"changed_hash"`
	All         string          `json:"all,omitempty"`
	Forced      bool            `json:"forced"`
	Trust       int             `json:"trust"`
	Steps       []StepSelection `json:"steps"`
}

// StepSelection is the decision for one step of the configuration and the rule that took it; Units are the units a narrowed step runs.
type StepSelection struct {
	ID       string   `json:"id"`
	Decision string   `json:"decision"`
	Rule     string   `json:"rule"`
	Units    []string `json:"units,omitempty"`
	Streak   int      `json:"streak"`
}

// LedgerSchema is the version of a shadow ledger line.
const LedgerSchema = 1

// The verdicts of a shadow comparison: the selection agreed, missed a failure, failed alone, disagreed once and not again,
// or could not be judged because a side was cancelled, timed out, stopped or left no results.
const (
	VerdictAgree    = "agree"
	VerdictMiss     = "miss"
	VerdictDiffer   = "differ"
	VerdictFlaky    = "flaky"
	VerdictUnproven = "unproven"
)

// ShadowEntry is one line of .shinsoku/shadow/ledger.jsonl: a selected run and a full run of the same tree, compared step by step.
type ShadowEntry struct {
	Schema      int          `json:"schema"`
	Time        time.Time    `json:"time"`
	Gate        string       `json:"gate"`
	Commit      string       `json:"commit"`
	Tree        string       `json:"tree,omitempty"`
	Base        string       `json:"base"`
	Since       string       `json:"since"`
	Changed     int          `json:"changed"`
	ChangedHash string       `json:"changed_hash"`
	SelectedRun string       `json:"selected_run"`
	FullRun     string       `json:"full_run"`
	Steps       []ShadowStep `json:"steps"`
}

// ShadowStep is the comparison of one step of the configuration: what the selection decided, both outcomes, the verdict and the wall it saved.
type ShadowStep struct {
	ID             string `json:"id"`
	Selected       bool   `json:"selected"`
	Decision       string `json:"decision"`
	SelectedStatus Status `json:"selected_status"`
	FullStatus     Status `json:"full_status"`
	Verdict        string `json:"verdict"`
	Reason         string `json:"reason,omitempty"`
	SavedMS        int64  `json:"saved_ms"`
}
