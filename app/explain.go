package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/config/schemadoc"
	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/core/plan"
	"github.com/versatile-sh/shinsoku/golist"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

const explainVersion = 1

const explainShown = 10

const (
	againstLocal  = "local"
	againstRemote = "remote"
)

var explainCommand = command{
	name: "explain", args: "<task...> [--against local|remote|<run>]", summary: "Say why a task missed the cache: the first key components that changed since its last stored entry.",
	about: "shinsoku explain <task> recomputes the key of a task and, on a miss, compares its components with those stored beside the latest\n" +
		"entry of that task: a file, a deleted file, a variable, a need's key, the command, the flags, a tool's output. A variable is\n" +
		"named, never printed. With a hit it says which side holds it; with no earlier entry it says so. It runs nothing and writes\n" +
		"no entry. It takes the flags of run that change a key or reach the remote cache.",
	options: []option{
		{[]string{"against"}, "<local|remote|run>", "what to compare with: the latest local entry of the task (default), the remote cache (which only says\nwhether it holds the key: remote entries keep no components), or the entry a run stored, by its name"},
		{[]string{"json"}, "", "print JSON: schema, gate, against and, per task, key, status, held, differences; see shinsoku schema explain"},
		gateOption,
		{[]string{"cache"}, "<local:rw,remote:r>", "which caches are read, as for run; the remote needs --api"},
		cacheDirRunOption,
		{[]string{"api"}, "<url>", "remote cache API (or SHINSOKU_API, TURBO_API)"},
		{[]string{"token"}, "<token>", "Bearer token of the remote cache; never printed"},
		{[]string{"team"}, "<id|slug>", "team of the remote cache"},
		{[]string{"signature"}, "", "require a valid signature on remote entries"},
		{[]string{"env-mode"}, "<loose|strict>", "the environment mode of the key, as for run"},
		cwdOption,
	},
}

type explainPrevious struct {
	Run  string    `json:"run"`
	Key  string    `json:"key"`
	Time time.Time `json:"time"`
}

type explainTask struct {
	Task        string             `json:"task"`
	Key         string             `json:"key,omitempty"`
	Status      string             `json:"status"`
	Held        string             `json:"held,omitempty"`
	Decision    string             `json:"decision,omitempty"`
	Reason      string             `json:"reason,omitempty"`
	Previous    *explainPrevious   `json:"previous,omitempty"`
	Differences []cache.Difference `json:"differences"`
}

type explainReport struct {
	Schema  int           `json:"schema"`
	Gate    string        `json:"gate"`
	Against string        `json:"against"`
	Tasks   []explainTask `json:"tasks"`
}

const (
	statusHit         = "hit"
	statusMiss        = "miss"
	statusUncacheable = "uncacheable"
)

func takeAgainst(args []string) (string, []string, error) {
	var rest []string
	against := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return against, append(rest, args[i:]...), nil
		case a == "--against" || a == "-against":
			if i+1 >= len(args) {
				return "", nil, badUsage("--against needs local, remote or the name of a run (see shinsoku explain --help)")
			}
			against = args[i+1]
			i++
		case strings.HasPrefix(a, "--against="):
			against = strings.TrimPrefix(a, "--against=")
		default:
			rest = append(rest, a)
		}
	}
	return against, rest, nil
}

func explainCmd(ctx context.Context, env Env, args []string, stdout, stderr io.Writer) error {
	against, args, err := takeAgainst(args)
	if err != nil {
		return err
	}
	o, err := parseRunEnv(args, env.CPUs, env.lookup)
	if err != nil {
		return badUsageOf(err, "explain")
	}
	if len(o.tasks) == 0 {
		return badUsage("explain takes the task to explain (see shinsoku explain --help)")
	}
	if o.dry != "" || o.graph {
		return badUsage("explain takes no --dry or --graph (see shinsoku explain --help)")
	}
	if env, err = env.at(o.cwd); err != nil {
		return err
	}
	o.explain, o.against = true, against
	if o.against == "" {
		o.against = againstLocal
	}
	return runRecorded(ctx, env, o, nil, stdout, stderr)
}

func badUsageOf(err error, command string) error {
	var u usageError
	if errors.As(err, &u) {
		return err
	}
	return badUsage(fmt.Sprintf("%v (see shinsoku %s --help)", err, command))
}

func explainRun(ctx context.Context, env Env, gate port.Gate, spec *cacheSpec, o runOptions, stdout, stderr io.Writer) error {
	if spec == nil {
		return badUsage(fmt.Sprintf("gate %s has no cache to explain, or the run turns it off (fix: add cache: {agreements: 20} to the gate, and leave out --no-cache and --cache=)", gate.Name))
	}
	spec.mode.Read = true
	spec.access.Local.Read = true
	store, err := env.specStore(ctx, spec)
	if err != nil {
		return err
	}
	k := &keyer{env: env, spec: spec, tools: map[string]cache.Tool{}, lists: map[string]golist.Closure{}}
	if git, ok := env.Registry.Repo.Head(ctx, env.Dir); ok {
		k.dirty, spec.mode.Tree = git.Dirty, git.Tree
	}
	pre, err := prepare(ctx, k, store, gate, false, stderr)
	drainRemote(store, stderr)
	if err != nil {
		return err
	}
	report := explainReport{Schema: explainVersion, Gate: spec.full.Name, Against: o.against, Tasks: []explainTask{}}
	var ids []string
	for _, t := range o.tasks {
		for _, id := range plan.Named(gate, t) {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	for _, id := range ids {
		report.Tasks = append(report.Tasks, explainOne(env, spec, k, pre, id, o.against))
	}
	if o.asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(report)
	}
	printExplain(stdout, report)
	return nil
}

func explainOne(env Env, spec *cacheSpec, k *keyer, pre prepared, id, against string) explainTask {
	kd := pre.keyed[id]
	t := explainTask{Task: id, Key: kd.Key, Differences: []cache.Difference{}}
	if kd.Key == "" {
		t.Status, t.Reason = statusUncacheable, kd.Reason
		return t
	}
	if e, hit := pre.entries[id]; hit {
		d := pre.decisions[id]
		t.Status, t.Held, t.Decision, t.Reason = statusHit, againstLocal, d.Decision, d.Reason
		if e.Remote {
			t.Held = againstRemote
		}
		t.Previous = &explainPrevious{Run: e.Run, Key: e.Key, Time: e.Time}
		return t
	}
	t.Status = statusMiss
	if against == againstRemote {
		t.Reason = "the remote cache does not hold this key; remote entries keep no key components, so there is nothing to compare (fix: --against local)"
		return t
	}
	cur := cache.Summarize(pre.ingr[id], goKeyFlags(k.original(id)))
	prev, why := previousOf(env, spec.full.Name, id, kd.Key, against)
	if prev == nil {
		t.Reason = why
		return t
	}
	t.Previous = &explainPrevious{Run: prev.Run, Key: prev.Key, Time: prev.Time}
	if prev.Key == kd.Key {
		t.Reason = "its entry is gone from the cache (evicted or cleared); nothing changed since run " + prev.Run
		return t
	}
	t.Differences = cur.Differences(*prev)
	if len(t.Differences) == 0 {
		t.Reason = "the key differs and no stored component does: the entry was written by another build of shinsoku, or a component is not kept"
	}
	return t
}

func previousOf(env Env, gate, id, key, against string) (*cache.Components, string) {
	kept, err := env.components().list(gate, id)
	if err != nil {
		return nil, "the stored key components cannot be read: " + err.Error()
	}
	if against != againstLocal {
		for i := range kept {
			if kept[i].Run == against {
				return &kept[i], ""
			}
		}
		return nil, fmt.Sprintf("run %s stored no entry of this task with its key components", against)
	}
	for i := range kept {
		if kept[i].Key != key {
			return &kept[i], ""
		}
	}
	if len(kept) > 0 {
		return &kept[0], ""
	}
	return nil, "no earlier entry of this task kept its key components: it never passed here, or its entry predates explain"
}

func printExplain(w io.Writer, r explainReport) {
	for _, t := range r.Tasks {
		switch t.Status {
		case statusUncacheable:
			fmt.Fprintf(w, "%s  not cached: %s\n", t.Task, t.Reason)
		case statusHit:
			fmt.Fprintf(w, "%s  hit in the %s cache: the entry of run %s holds this key, so nothing changed", t.Task, t.Held, t.Previous.Run)
			if t.Decision != schema.CacheServed && t.Reason != "" {
				fmt.Fprintf(w, "; it is not used yet: %s", t.Reason)
			}
			fmt.Fprintln(w)
		default:
			printMiss(w, t)
		}
	}
}

func printMiss(w io.Writer, t explainTask) {
	if t.Previous == nil || len(t.Differences) == 0 {
		fmt.Fprintf(w, "%s  miss: %s\n", t.Task, t.Reason)
		return
	}
	fmt.Fprintf(w, "%s  miss: changed since the entry of run %s (%s):\n", t.Task, t.Previous.Run, t.Previous.Time.UTC().Format(time.RFC3339))
	for i, d := range t.Differences {
		if i == explainShown {
			fmt.Fprintf(w, "  and %d more (--json lists them all)\n", len(t.Differences)-explainShown)
			break
		}
		fmt.Fprintf(w, "  %s\n", d.Line)
	}
}

func explainSchema() []byte {
	diff := schemadoc.Object("One change between the entry and the current key.", map[string]schemadoc.Schema{
		"class":  schemadoc.Enum("The kind of component.", cache.ClassCommand, cache.ClassFlags, cache.ClassDir, cache.ClassIsolate, cache.ClassVariable, cache.ClassNeed, cache.ClassTool, cache.ClassFile, cache.ClassGlobal, cache.ClassModule, cache.ClassPackage, cache.ClassExternal, cache.ClassDefinition),
		"name":   schemadoc.Str("The name that changed: a path, a variable, a task or a tool; empty for command, flags, dir and isolate. A variable is named, never valued."),
		"change": schemadoc.Enum("How it changed.", cache.Added, cache.Removed, cache.Changed),
		"line":   schemadoc.Str("The sentence the text output prints."),
	}, "class", "name", "change", "line")
	previous := schemadoc.Object("The entry the key was compared with, or the entry that holds it.", map[string]schemadoc.Schema{
		"run":  schemadoc.Str("The run that stored it."),
		"key":  schemadoc.Str("Its key."),
		"time": schemadoc.Str("When it was stored, RFC 3339."),
	}, "run", "key", "time")
	task := schemadoc.Object("One task.", map[string]schemadoc.Schema{
		"task":        schemadoc.Str("The task id."),
		"key":         schemadoc.Str("Its current cache key; absent when it has none."),
		"status":      schemadoc.Enum("hit: an entry holds the key; miss: none does; uncacheable: the task has no key.", statusHit, statusMiss, statusUncacheable),
		"held":        schemadoc.Enum("The cache that holds the key, for a hit.", againstLocal, againstRemote),
		"decision":    schemadoc.Str("What a run would do with a hit: served, shadow, producer and so on."),
		"reason":      schemadoc.Str("Why, when there is nothing to list: no earlier entry, a hit not used yet, an uncacheable task."),
		"previous":    previous,
		"differences": schemadoc.List("What changed since the entry; empty for a hit or when none is known.", diff),
	}, "task", "status", "differences")
	return schemadoc.Marshal(schemadoc.Document("shinsoku explain --json", schemadoc.Object("The result of explain.", map[string]schemadoc.Schema{
		"schema":  schemadoc.Const("The version of this shape.", explainVersion),
		"gate":    schemadoc.Str("The gate explained."),
		"against": schemadoc.Str("local, remote or the name of a run."),
		"tasks":   schemadoc.List("One entry per task named, workspace tasks expanded.", task),
	}, "schema", "gate", "against", "tasks")))
}
