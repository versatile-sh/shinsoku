// Package port declares what the core needs from outside: step sources, an executor, reporters, a run store, a clock and the repository state.
package port

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/versatile-sh/shinsoku/schema"
)

// ErrNotFound is returned when a run, a gate or a task does not exist.
var ErrNotFound = errors.New("not found")

// ErrInvalid is returned when a configuration or an argument breaks a rule; the message names the fix.
var ErrInvalid = errors.New("invalid")

// ErrShallow is returned when a shallow clone lacks the history a git range needs.
var ErrShallow = errors.New("shallow clone")

// Clock returns the current time; the composition root passes time.Now, tests pass a fake.
type Clock func() time.Time

// IsolateWorktree runs a step in a fresh detached git worktree of HEAD.
const IsolateWorktree = "worktree"

// GoTask names the packages a step's result depends on and the go flags that change which files compile.
type GoTask struct {
	Packages []string
	Flags    string
}

// TurboDefault is the inputs entry that restores a package's default files where it stands in the list.
const TurboDefault = "$TURBO_DEFAULT$"

// TurboRoot is the inputs prefix that anchors the rest of the glob at the repository root.
const TurboRoot = "$TURBO_ROOT$/"

// Step is one unit of a gate, run through sh in Dir; Script marks a task of every workspace package and Package names the package of one.
// Persistent, Interactive, Interruptible and With shape a task that never ends; Declared, PassThrough and EnvStrict the environment; Outputs, NoCache, Go and DefaultInputs its result and key; OutputLogs sets its live lines; Description documents it.
type Step struct {
	ID            string
	Script        bool
	Package       string
	Run           []string
	Dir           string
	Env           map[string]string
	Declared      []string
	PassThrough   []string
	EnvStrict     bool
	Needs         []string
	Locks         []string
	Timeout       time.Duration
	Isolate       string
	Inputs        []string
	Outputs       []string
	OutputsSet    bool
	NoCache       bool
	OutputLogs    string
	DefaultInputs bool
	Go            *GoTask
	Persistent    bool
	Interactive   bool
	Interruptible bool
	With          []string
	Tags          []string
	Deferred      []DeferredInput
	Description   string
}

// DeferredInput is an inputs entry hashed when its task starts, after its needs ended; Mode jit hashes the files Globs match.
// Mode dependencyOutputs hashes the files of the needs From that match both their Outputs and Globs.
type DeferredInput struct {
	Mode    string
	Globs   []string
	From    []string
	Outputs []string
}

// The modes of a deferred input.
const (
	DeferJIT               = "jit"
	DeferDependencyOutputs = "dependencyOutputs"
)

// SourceOptions names the nested tasks whose commands become steps, and those whose commands do not chain.
type SourceOptions struct {
	Expand      []string
	Independent []string
}

// Gate is a named list of steps in file order, with what reaches all of them: Always, Cache, Tools, Tasks, EnvMode,
// Concurrency, the global.inputs prepended to each step's inputs, and the futureFlags; docs/configuration.md has each field.
type Gate struct {
	Name        string
	Steps       []Step
	Always      []string
	Cache       *CacheConfig
	Tools       []string
	Tasks       map[string][]string
	EnvMode     string
	Concurrency string
	Inputs      []string
	Future      FutureFlags
}

// Package is one package of a JS workspace: name, directory, scripts and the workspace packages it depends on, sorted.
// Tasks holds the definitions its turbo.json sets, resolved against the root; Without the tasks that file excludes.
type Package struct {
	Name    string
	Dir     string
	Version string
	Scripts map[string]string
	Deps    []string
	Tasks   map[string]Step
	Without []string
}

// Workspace is a JS workspace: the package manager that runs its scripts and its packages, sorted by name.
type Workspace struct {
	Manager  string
	Packages []Package
}

// WorkspaceReader reads the JS workspace rooted at root; ok is false when root holds none.
type WorkspaceReader interface {
	Workspace(root string) (w Workspace, ok bool, err error)
}

// Config is a whole configuration file, whatever its format: its gates in file order, the run view (UI) it asks for, its
// remoteCache key (nil when absent) and Notices, one line for each key it holds that shinsoku ignores.
type Config struct {
	Gates         []Gate
	UI            string
	Remote        *RemoteCache
	Notices       []string
	Otel          *Otel
	AgentGuidance bool
}

// FutureFlags are the futureFlags of the root configuration that shinsoku acts on.
type FutureFlags struct {
	GlobalConfiguration                bool
	AffectedUsingTaskInputs            bool
	FilterUsingTasks                   bool
	WatchUsingTaskInputs               bool
	HashFilePermissions                bool
	ErrorsOnlyShowHash                 bool
	LongerSignatureKey                 bool
	GithubActionsRemoteBaseRefFallback bool
	PruneIncludesGlobalFiles           bool
	StrictTaskEntrypointSelection      bool
	ExperimentalObservability          bool
}

// Otel is experimentalObservability.otel of the configuration: an OTLP metrics exporter; a nil switch is unset.
type Otel struct {
	Enabled             *bool
	Protocol            string
	Endpoint            string
	Headers             map[string]string
	Timeout             time.Duration
	Interval            time.Duration
	Resource            map[string]string
	RunSummary          *bool
	TaskDetails         *bool
	RunID               bool
	ScmRevision         bool
	TaskID              bool
	TaskHashes          bool
	UseRemoteCacheToken bool
}

// RemoteCache is the remoteCache key of the configuration; a nil switch or a zero value is unset, and a flag, a variable
// or the repository link wins over each field.
type RemoteCache struct {
	Enabled       *bool
	Signature     *bool
	Preflight     *bool
	Timeout       time.Duration
	UploadTimeout time.Duration
	APIURL        string
	LoginURL      string
	TeamID        string
	TeamSlug      string
}

// ConfigFormat reads and writes one configuration file format into Config; File is the name it has at the project root.
type ConfigFormat interface {
	File() string
	Parse(path string, data []byte) (Config, error)
	Encode(cfg Config) ([]byte, error)
	Starter() []byte
}

// StepSource turns a foreign task runner into a gate; arg names what to read, for example a task name.
type StepSource interface {
	Gate(ctx context.Context, root, arg string, opts SourceOptions) (Gate, error)
}

// Invocation is one step to execute, with the absolute paths it runs in and writes to; Stdin is the terminal an interactive step reads, nil for none.
// Env is set over the step's own variables and never reaches its key.
type Invocation struct {
	Step   Step
	Dir    string
	Log    string
	TmpDir string
	Stdin  *os.File
	Env    map[string]string
}

// Outcome is how one execution ended and what the kernel accounted for it.
type Outcome struct {
	Status     schema.Status
	ExitCode   int
	UserCPU    time.Duration
	SystemCPU  time.Duration
	PeakRSSKiB int64
	Reason     string
}

// Executor runs one step to its end; ctx cancellation stops it and it reports cancelled.
type Executor interface {
	Execute(ctx context.Context, inv Invocation) Outcome
}

// Wave is a set of steps whose needs are all in earlier waves.
type Wave struct {
	Steps []Step
}

// PlanView is what shinsoku run --dry shows: the waves of the gate and, when a cache is configured, the cache.
type PlanView struct {
	Gate  string
	Waves []Wave
	Cache *schema.CachePlan
}

// Reporter renders a run and a plan.
type Reporter interface {
	Run(w io.Writer, dir RunDir, r schema.Report) error
	Plan(w io.Writer, p PlanView) error
}

// Store keeps run records: Create reserves a new run directory that is never reused.
type Store interface {
	Create(name string) (RunDir, error)
	Save(dir RunDir, r schema.Report) error
	Load(ref string) (schema.Report, RunDir, error)
	Latest() (schema.Report, RunDir, error)
}

// RunDir is the directory of one run and the paths of its files.
type RunDir struct {
	Name string
	Path string
}

// Repo reads the state of the repository a run starts in; ok is false outside a repository.
type Repo interface {
	Head(ctx context.Context, dir string) (git schema.Git, ok bool)
	IsRepo(ctx context.Context, dir string) bool
	AddWorktree(ctx context.Context, dir, path string) error
	RemoveWorktree(ctx context.Context, dir, path string) error
}
