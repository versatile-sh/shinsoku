// Package jsonfile reads and writes shinsoku.json, shaped like turbo.json: one gate named check whose tasks are its steps.
package jsonfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/core/plan"
	"github.com/versatile-sh/shinsoku/port"
)

// Name is the file name of this format at the project root.
const Name = "shinsoku.json"

// Gate is the name of the one gate a shinsoku.json holds.
const Gate = "check"

// Format is the port.ConfigFormat of shinsoku.json.
type Format struct{}

// File implements port.ConfigFormat.
func (Format) File() string { return Name }

// Parse implements port.ConfigFormat.
func (Format) Parse(path string, data []byte) (port.Config, error) { return Parse(path, data) }

// Encode implements port.ConfigFormat.
func (Format) Encode(cfg port.Config) ([]byte, error) { return Encode(cfg) }

// Starter implements port.ConfigFormat.
func (Format) Starter() []byte { return Starter() }

var topKeys = []string{"$schema", "tasks", "globalDependencies", "globalEnv", "env", "globalPassThroughEnv", "envMode", "concurrency", "cache", "cacheDir", "cacheMaxAge", "cacheMaxSize", "tools", "ui", "boundaries", "remoteCache", "futureFlags", "global", "experimentalObservability", "agentGuidance"}

var taskKeys = []string{"command", "dependsOn", "inputs", "outputs", "cache", "outputLogs", "env", "passThroughEnv", "dir", "locks", "isolate", "timeout", "go", "persistent", "interactive", "interruptible", "with", "tags", "description"}

// Parse reads shinsoku.json content, comments and trailing commas allowed; path is only used in messages. Any broken rule fails the whole file.
func Parse(path string, data []byte) (port.Config, error) {
	d, err := parse(data)
	if err != nil {
		return port.Config{}, fmt.Errorf("%s: %w", path, invalidError{err})
	}
	for i, n := range d.notices {
		d.notices[i] = path + ": " + n
	}
	return port.Config{Gates: []port.Gate{d.gate}, UI: d.ui, Remote: d.remote, Notices: d.notices, Otel: d.otel, AgentGuidance: d.agents}, nil
}

type document struct {
	gate     port.Gate
	ui       string
	env      map[string]string
	declared []string
	passed   []string
	tasks    map[string]json.RawMessage
	order    []string
	notices  []string
	remote   *port.RemoteCache
	future   port.FutureFlags
	otel     *port.Otel
	agents   bool
}

func parse(data []byte) (document, error) {
	d, err := read(data)
	if err != nil {
		return document{}, err
	}
	for _, id := range d.order {
		s, err := d.step(id, d.tasks[id])
		if err != nil {
			return document{}, err
		}
		d.gate.Steps = append(d.gate.Steps, s)
	}
	if err := plan.ValidateFile(d.gate); err != nil {
		return document{}, err
	}
	return d, nil
}

func read(data []byte) (document, error) {
	data, err := stripJSONC(data)
	if err != nil {
		return document{}, err
	}
	top, _, err := object(data, "the file", slices.Concat(topKeys, ignoredTop(), rejectedTop()), "the file takes "+topFix)
	if err != nil {
		return document{}, err
	}
	d := document{gate: port.Gate{Name: Gate}}
	var notes []string
	if d.future, notes, err = futureFlagsOf(top["futureFlags"]); err != nil {
		return document{}, err
	}
	if top, d.gate.Inputs, err = liftGlobal(top, d.future.GlobalConfiguration); err != nil {
		return document{}, err
	}
	d.gate.Future = d.future
	if raw := top["experimentalObservability"]; raw != nil {
		if d.otel, err = observabilityOf(raw, d.future.ExperimentalObservability); err != nil {
			return document{}, err
		}
	}
	if d.notices, err = ignoredKeys(top); err != nil {
		return document{}, err
	}
	d.notices = append(d.notices, notes...)
	if _, err := boundariesOf(top["boundaries"]); err != nil {
		return document{}, err
	}
	if d.remote, notes, err = remoteCacheOf(top["remoteCache"]); err != nil {
		return document{}, err
	}
	d.notices = append(d.notices, notes...)
	if err := decode(top["agentGuidance"], &d.agents, "agentGuidance", "true or false"); err != nil {
		return document{}, err
	}
	if err := decode(top["ui"], &d.ui, "ui", "stream or tui"); err != nil {
		return document{}, err
	}
	if err := plan.ValidateUI(d.ui); err != nil {
		return document{}, err
	}
	g := &d.gate
	if err := decode(top["globalDependencies"], &g.Always, "globalDependencies", "a list of globs"); err != nil {
		return document{}, err
	}
	if d.env, d.declared, err = gateEnv(top); err != nil {
		return document{}, err
	}
	if err := decode(top["globalPassThroughEnv"], &d.passed, "globalPassThroughEnv", "a list of variable names"); err != nil {
		return document{}, err
	}
	if err := decode(top["envMode"], &g.EnvMode, "envMode", "loose or strict"); err != nil {
		return document{}, err
	}
	if g.EnvMode != "" && g.EnvMode != "loose" && g.EnvMode != "strict" {
		return document{}, fmt.Errorf("envMode %q is not loose or strict", g.EnvMode)
	}
	if g.Concurrency, err = concurrencyOf(top["concurrency"]); err != nil {
		return document{}, err
	}
	if top["cache"] != nil {
		if g.Cache, err = cacheConfig(top["cache"]); err != nil {
			return document{}, err
		}
	}
	if err := cacheLimits(top, g.Cache); err != nil {
		return document{}, err
	}
	if err := decode(top["tools"], &g.Tools, "tools", "a list of commands"); err != nil {
		return document{}, err
	}
	if top["tasks"] == nil {
		return document{}, errors.New(`no tasks (fix: add "tasks": {"test": {"command": "go test ./..."}})`)
	}
	if d.tasks, d.order, err = object(top["tasks"], "tasks", nil, ""); err != nil {
		return document{}, err
	}
	return d, nil
}

func (d *document) step(id string, raw json.RawMessage) (port.Step, error) {
	s, err := task(id, raw)
	if err != nil {
		return port.Step{}, err
	}
	d.notices = append(d.notices, ignoredTaskKeys(id, raw)...)
	s.Env = plan.MergeEnv(d.env, s.Env)
	s.Declared = slices.Concat(d.declared, s.Declared)
	s.PassThrough = slices.Concat(d.passed, s.PassThrough)
	return s, nil
}

func gateEnv(top map[string]json.RawMessage) (map[string]string, []string, error) {
	if top["globalEnv"] != nil && top["env"] != nil {
		return nil, nil, errors.New("both globalEnv and env are set (fix: keep one; they mean the same: variables every task gets)")
	}
	key := "globalEnv"
	if top["env"] != nil {
		key = "env"
	}
	return envFields(top[key], key)
}

func cacheLimits(top map[string]json.RawMessage, c *port.CacheConfig) error {
	var dir, age, size string
	for key, into := range map[string]*string{"cacheDir": &dir, "cacheMaxAge": &age, "cacheMaxSize": &size} {
		if err := decode(top[key], into, key, "a string"); err != nil {
			return err
		}
		if *into != "" && c == nil {
			return fmt.Errorf(`%s is set and caching is off (fix: add "cache": {"agreements": 20}, or remove %s)`, key, key)
		}
	}
	if c == nil {
		return nil
	}
	c.Dir = dir
	var err error
	if age != "" {
		if c.MaxAge, err = cache.ParseAge(age); err != nil {
			return fmt.Errorf("cacheMaxAge: %w", err)
		}
	}
	if size != "" {
		if c.MaxSize, err = cache.ParseSize(size); err != nil {
			return fmt.Errorf("cacheMaxSize: %w", err)
		}
	}
	return nil
}

func cacheConfig(raw json.RawMessage) (*port.CacheConfig, error) {
	var c struct {
		Agreements *int     `json:"agreements"`
		Store      string   `json:"store"`
		IgnoreEnv  []string `json:"ignore-env"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil || c.Agreements == nil {
		return nil, errors.New(`cache must be {"agreements": N} with optional "store" and "ignore-env" (fix: set "cache": {"agreements": 20}, or remove it to turn caching off)`)
	}
	if *c.Agreements < 1 {
		return nil, fmt.Errorf(`cache has agreements %d (fix: set "cache": {"agreements": 20}, at least 1, or remove cache to turn caching off)`, *c.Agreements)
	}
	return &port.CacheConfig{Agreements: *c.Agreements, Store: c.Store, IgnoreEnv: c.IgnoreEnv}, nil
}

func task(id string, raw json.RawMessage) (port.Step, error) {
	where := fmt.Sprintf("task %q", id)
	fields, _, err := object(raw, where, slices.Concat(taskKeys, ignoredTask()), "a task takes "+taskFix)
	if err != nil {
		return port.Step{}, err
	}
	s := port.Step{ID: id}
	if s.Run, err = strings1(fields["command"], where+" command", "a command or a list of commands"); err != nil {
		return port.Step{}, err
	}
	s.Script = fields["command"] == nil
	if err := decode(fields["dependsOn"], &s.Needs, where+" dependsOn", "a list of task names"); err != nil {
		return port.Step{}, err
	}
	if s.Inputs, s.Deferred, err = inputsOf(fields["inputs"], where+" inputs"); err != nil {
		return port.Step{}, err
	}
	if err := decode(fields["description"], &s.Description, where+" description", "a string"); err != nil {
		return port.Step{}, err
	}
	if err := decode(fields["tags"], &s.Tags, where+" tags", "a list of strings"); err != nil {
		return port.Step{}, err
	}
	if fields["outputs"] != nil {
		s.Outputs, s.OutputsSet = []string{}, true
		if err := decode(fields["outputs"], &s.Outputs, where+" outputs", "a list of globs"); err != nil {
			return port.Step{}, err
		}
	}
	cache := true
	if err := decode(fields["cache"], &cache, where+" cache", "true or false"); err != nil {
		return port.Step{}, err
	}
	s.NoCache = !cache
	if err := decode(fields["outputLogs"], &s.OutputLogs, where+" outputLogs", "full, hash-only, new-only, errors-only or none"); err != nil {
		return port.Step{}, err
	}
	if !slices.Contains([]string{"", "full", "hash-only", "new-only", "errors-only", "none"}, s.OutputLogs) {
		return port.Step{}, fmt.Errorf("%s outputLogs %q is not full, hash-only, new-only, errors-only or none", where, s.OutputLogs)
	}
	if s.Env, s.Declared, err = envFields(fields["env"], where+" env"); err != nil {
		return port.Step{}, err
	}
	if err := decode(fields["passThroughEnv"], &s.PassThrough, where+" passThroughEnv", "a list of variable names"); err != nil {
		return port.Step{}, err
	}
	if err := decode(fields["dir"], &s.Dir, where+" dir", "a directory relative to the project root"); err != nil {
		return port.Step{}, err
	}
	s.Dir = strings.TrimSuffix(s.Dir, "/")
	if err := decode(fields["locks"], &s.Locks, where+" locks", "a list of lock names"); err != nil {
		return port.Step{}, err
	}
	if err := decode(fields["isolate"], &s.Isolate, where+" isolate", `"worktree"`); err != nil {
		return port.Step{}, err
	}
	if s.Timeout, err = duration(fields["timeout"], where+" timeout"); err != nil {
		return port.Step{}, err
	}
	if err := persistence(&s, fields, where); err != nil {
		return port.Step{}, err
	}
	if fields["go"] != nil {
		if s.Go, err = goTask(fields["go"], where); err != nil {
			return port.Step{}, err
		}
	}
	return s, nil
}

func persistence(s *port.Step, fields map[string]json.RawMessage, where string) error {
	if err := decode(fields["persistent"], &s.Persistent, where+" persistent", "true or false"); err != nil {
		return err
	}
	if err := decode(fields["interactive"], &s.Interactive, where+" interactive", "true or false"); err != nil {
		return err
	}
	if err := decode(fields["interruptible"], &s.Interruptible, where+" interruptible", "true or false"); err != nil {
		return err
	}
	return decode(fields["with"], &s.With, where+" with", "a list of task names")
}

func goTask(raw json.RawMessage, where string) (*port.GoTask, error) {
	fields, _, err := object(raw, where+" go", []string{"packages", "flags"}, "go takes packages and flags")
	if err != nil {
		return nil, err
	}
	var packages []string
	if err := decode(fields["packages"], &packages, where+" go packages", "a list of package patterns"); err != nil {
		return nil, err
	}
	var flags string
	if err := decode(fields["flags"], &flags, where+" go flags", "a string"); err != nil {
		return nil, err
	}
	return &port.GoTask{Packages: packages, Flags: flags}, nil
}

func strings1(raw json.RawMessage, where, want string) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}, nil
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("%s must be %s", where, want)
	}
	return list, nil
}

func envFields(raw json.RawMessage, where string) (map[string]string, []string, error) {
	if raw == nil {
		return nil, nil, nil
	}
	var names []string
	if json.Unmarshal(raw, &names) == nil {
		return nil, names, nil
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, nil, fmt.Errorf(`%s must be a list of names, for example ["NODE_ENV", "NEXT_PUBLIC_*", "!SECRET"], or map names to string values, for example {"CGO_ENABLED": "0"}`, where)
	}
	return m, nil, nil
}

func duration(raw json.RawMessage, where string) (time.Duration, error) {
	if raw == nil {
		return 0, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return 0, fmt.Errorf(`%s must be a duration such as "90s" or "30m"`, where)
	}
	d, err := time.ParseDuration(text)
	if err != nil {
		return 0, fmt.Errorf(`%s %q is not a duration such as "90s" or "30m"`, where, text)
	}
	return d, nil
}

func decode(raw json.RawMessage, into any, where, want string) error {
	if raw == nil {
		return nil
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("%s must be %s", where, want)
	}
	return nil
}

func object(raw json.RawMessage, where string, allowed []string, fix string) (map[string]json.RawMessage, []string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, nil, fmt.Errorf("%s must be a JSON object", where)
	}
	fields := map[string]json.RawMessage{}
	var order []string
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", where, err)
		}
		key, _ := t.(string)
		if allowed != nil && !slices.Contains(allowed, key) {
			return nil, nil, fmt.Errorf("unknown key %q in %s (fix: %s)", key, where, fix)
		}
		if _, dup := fields[key]; dup {
			return nil, nil, fmt.Errorf("%s has %q twice (fix: keep one)", where, key)
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, nil, fmt.Errorf("%s, key %q: %w", where, key, err)
		}
		fields[key] = val
		order = append(order, key)
	}
	if _, err := dec.Token(); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", where, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, nil, fmt.Errorf("%s has content after its closing brace", where)
	}
	return fields, order, nil
}

type invalidError struct{ err error }

func (e invalidError) Error() string        { return e.err.Error() }
func (e invalidError) Unwrap() error        { return e.err }
func (e invalidError) Is(target error) bool { return target == port.ErrInvalid }

type pair struct {
	key string
	val any
}

type ordered []pair

func (o ordered) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, p := range o {
		if i > 0 {
			buf.WriteByte(',')
		}
		k, err := marshal(p.key)
		if err != nil {
			return nil, err
		}
		v, err := marshal(p.val)
		if err != nil {
			return nil, err
		}
		buf.Write(k)
		buf.WriteByte(':')
		buf.Write(v)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// Encode writes cfg as shinsoku.json: its one gate's steps as tasks in order, a single command as a string.
func Encode(cfg port.Config) ([]byte, error) {
	if len(cfg.Gates) != 1 {
		return nil, fmt.Errorf("%s holds exactly one gate, and %d were given (fix: write shinsoku.yml, which holds several): %w", Name, len(cfg.Gates), port.ErrInvalid)
	}
	g := cfg.Gates[0]
	for _, s := range g.Steps {
		if len(s.Env) > 0 && len(s.Declared) > 0 {
			return nil, fmt.Errorf("task %q sets values and declares names, and one env holds only one of them (fix: keep the values in env and drop the declared names, or the reverse): %w", s.ID, port.ErrInvalid)
		}
	}
	var doc ordered
	if g.EnvMode != "" {
		doc = append(doc, pair{"envMode", g.EnvMode})
	}
	if cfg.UI != "" {
		doc = append(doc, pair{"ui", cfg.UI})
	}
	if g.Concurrency != "" {
		doc = append(doc, pair{"concurrency", g.Concurrency})
	}
	if len(g.Always) > 0 {
		doc = append(doc, pair{"globalDependencies", g.Always})
	}
	if g.Cache != nil {
		c := ordered{{"agreements", g.Cache.Agreements}}
		if g.Cache.Store != "" {
			c = append(c, pair{"store", g.Cache.Store})
		}
		if len(g.Cache.IgnoreEnv) > 0 {
			c = append(c, pair{"ignore-env", g.Cache.IgnoreEnv})
		}
		doc = append(doc, pair{"cache", c})
	}
	if g.Cache != nil && g.Cache.Dir != "" {
		doc = append(doc, pair{"cacheDir", g.Cache.Dir})
	}
	if g.Cache != nil && g.Cache.MaxAge > 0 {
		doc = append(doc, pair{"cacheMaxAge", g.Cache.MaxAge.String()})
	}
	if g.Cache != nil && g.Cache.MaxSize > 0 {
		doc = append(doc, pair{"cacheMaxSize", strconv.FormatInt(g.Cache.MaxSize, 10)})
	}
	if len(g.Tools) > 0 {
		doc = append(doc, pair{"tools", g.Tools})
	}
	if cfg.Remote != nil {
		doc = append(doc, pair{"remoteCache", remoteCacheDoc(*cfg.Remote)})
	}
	if cfg.AgentGuidance {
		doc = append(doc, pair{"agentGuidance", true})
	}
	if cfg.Otel != nil {
		if !g.Future.ExperimentalObservability {
			return nil, fmt.Errorf(`experimentalObservability needs futureFlags.experimentalObservability (fix: set it, or drop the otel settings): %w`, port.ErrInvalid)
		}
		doc = append(doc, pair{"experimentalObservability", otelDoc(*cfg.Otel)})
	}
	if g.Future.GlobalConfiguration {
		var err error
		if doc, err = globalDoc(doc, g.Inputs); err != nil {
			return nil, err
		}
	}
	if g.Future != (port.FutureFlags{}) {
		doc = append(doc, pair{"futureFlags", futureDoc(g.Future)})
	}
	tasks := ordered{}
	for _, s := range g.Steps {
		tasks = append(tasks, pair{s.ID, taskOf(s)})
	}
	doc = append(doc, pair{"tasks", tasks})
	compact, err := marshal(doc)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, compact, "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

func taskOf(s port.Step) ordered {
	var t ordered
	switch {
	case s.Script:
	case len(s.Run) == 1:
		t = append(t, pair{"command", s.Run[0]})
	default:
		t = append(t, pair{"command", s.Run})
	}
	if len(s.Needs) > 0 {
		t = append(t, pair{"dependsOn", s.Needs})
	}
	if s.Dir != "" {
		t = append(t, pair{"dir", s.Dir})
	}
	if len(s.Env) > 0 {
		env := ordered{}
		for _, k := range slices.Sorted(maps.Keys(s.Env)) {
			env = append(env, pair{k, s.Env[k]})
		}
		t = append(t, pair{"env", env})
	}
	if len(s.Declared) > 0 {
		t = append(t, pair{"env", s.Declared})
	}
	if len(s.PassThrough) > 0 {
		t = append(t, pair{"passThroughEnv", s.PassThrough})
	}
	if len(s.Locks) > 0 {
		t = append(t, pair{"locks", s.Locks})
	}
	if s.Timeout > 0 {
		t = append(t, pair{"timeout", s.Timeout.String()})
	}
	if s.Isolate != "" {
		t = append(t, pair{"isolate", s.Isolate})
	}
	if len(s.Inputs) > 0 || len(s.Deferred) > 0 {
		t = append(t, pair{"inputs", encodeInputs(s)})
	}
	if len(s.Tags) > 0 {
		t = append(t, pair{"tags", s.Tags})
	}
	if s.Description != "" {
		t = append(t, pair{"description", s.Description})
	}
	if s.OutputsSet {
		t = append(t, pair{"outputs", s.Outputs})
	}
	if s.NoCache {
		t = append(t, pair{"cache", false})
	}
	if s.Persistent {
		t = append(t, pair{"persistent", true})
	}
	if s.Interactive {
		t = append(t, pair{"interactive", true})
	}
	if s.Interruptible {
		t = append(t, pair{"interruptible", true})
	}
	if len(s.With) > 0 {
		t = append(t, pair{"with", s.With})
	}
	if s.OutputLogs != "" {
		t = append(t, pair{"outputLogs", s.OutputLogs})
	}
	if s.Go != nil {
		g := ordered{}
		if len(s.Go.Packages) > 0 {
			g = append(g, pair{"packages", s.Go.Packages})
		}
		if s.Go.Flags != "" {
			g = append(g, pair{"flags", s.Go.Flags})
		}
		t = append(t, pair{"go", g})
	}
	return t
}

// Starter is the shinsoku.json written when no task runner is detected.
func Starter() []byte {
	g := port.Gate{Name: Gate, Steps: []port.Step{
		{ID: "build", Run: []string{`echo "replace with your build command"`}},
		{ID: "lint", Run: []string{`echo "replace with your lint command"`}, Needs: []string{"build"}},
		{ID: "test", Run: []string{`echo "replace with your test command"`}, Needs: []string{"build"}, Timeout: 30 * time.Minute},
	}}
	data, err := Encode(port.Config{Gates: []port.Gate{g}})
	if err != nil {
		panic(err)
	}
	return data
}

func concurrencyOf(raw json.RawMessage) (string, error) {
	if raw == nil {
		return "", nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil && text != "" {
		return text, nil
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String(), nil
	}
	return "", errors.New(`concurrency must be a whole number of at least 1 or a percentage of the CPUs, for example "4" or "50%"`)
}

const inputsWant = `a list of globs and {"mode": "jit", "globs": [...]} objects`

func inputsOf(raw json.RawMessage, where string) ([]string, []port.DeferredInput, error) {
	if raw == nil {
		return nil, nil, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, nil, fmt.Errorf("%s must be %s", where, inputsWant)
	}
	globs, deferred := []string{}, []port.DeferredInput(nil)
	for i, item := range items {
		var glob string
		if json.Unmarshal(item, &glob) == nil {
			globs = append(globs, glob)
			continue
		}
		d, err := deferredOf(item, fmt.Sprintf("%s entry %d", where, i+1))
		if err != nil {
			return nil, nil, err
		}
		deferred = append(deferred, d)
	}
	return globs, deferred, nil
}

func deferredOf(raw json.RawMessage, where string) (port.DeferredInput, error) {
	fields, _, err := object(raw, where, []string{"mode", "globs", "from"}, `an object takes mode, globs and, with mode dependencyOutputs, from`)
	if err != nil {
		return port.DeferredInput{}, fmt.Errorf("%w (an entry is a glob or an object)", err)
	}
	var d port.DeferredInput
	if err := decode(fields["mode"], &d.Mode, where+" mode", `"jit" or "dependencyOutputs"`); err != nil {
		return port.DeferredInput{}, err
	}
	switch d.Mode {
	case port.DeferJIT:
		if fields["from"] != nil {
			return port.DeferredInput{}, fmt.Errorf("%s: from is only valid with mode dependencyOutputs (fix: remove from)", where)
		}
	case port.DeferDependencyOutputs:
		if err := decode(fields["from"], &d.From, where+" from", "a list of dependsOn entries"); err != nil {
			return port.DeferredInput{}, err
		}
		if fields["from"] != nil && len(d.From) == 0 || slices.Contains(d.From, "") {
			return port.DeferredInput{}, fmt.Errorf("%s: from is empty (fix: leave it out to use every dependsOn task, or name some)", where)
		}
	default:
		return port.DeferredInput{}, fmt.Errorf(`%s: mode %q is not "jit" or "dependencyOutputs"`, where, d.Mode)
	}
	if err := decode(fields["globs"], &d.Globs, where+" globs", "a list of globs"); err != nil {
		return port.DeferredInput{}, err
	}
	if len(d.Globs) == 0 {
		return port.DeferredInput{}, fmt.Errorf("%s: globs is empty (fix: list the files to hash when the task starts)", where)
	}
	return d, nil
}

func encodeInputs(s port.Step) []any {
	out := make([]any, 0, len(s.Inputs)+len(s.Deferred))
	for _, g := range s.Inputs {
		out = append(out, g)
	}
	for _, d := range s.Deferred {
		entry := ordered{{"mode", d.Mode}, {"globs", d.Globs}}
		if len(d.From) > 0 {
			entry = append(entry, pair{"from", d.From})
		}
		out = append(out, entry)
	}
	return out
}
