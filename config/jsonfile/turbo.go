package jsonfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
)

const topFix = "$schema, tasks, globalDependencies, globalEnv (or env), globalPassThroughEnv, envMode, cache, cacheDir, cacheMaxAge, cacheMaxSize, tools and ui; the keys of the turbo.json table in the README are accepted and ignored or refused by name"

const taskFix = "command, dependsOn, inputs, outputs, outputLogs, cache, env, passThroughEnv, dir, locks, isolate, timeout, go, persistent, interactive, interruptible and with; description and tags are accepted and ignored"

type reason struct{ key, why string }

var ignoredTopTable = []reason{
	{"extends", "only a package turbo.json extends, and Turborepo ignores it in the root too"},
	{"tags", "they label packages for turbo boundaries, which shinsoku does not run"},
	{"boundaries", "turbo boundaries is not a shinsoku command"},
	{"remoteCache", "shinsoku has no remote cache; results are cached on this machine"},
	{"daemon", "Turborepo no longer uses it"},
	{"concurrency", "pass --concurrency to shinsoku run"},
	{"noUpdateNotifier", "shinsoku has no update notifier"},
	{"dangerouslyDisablePackageManagerCheck", "shinsoku does not check the package manager version"},
}

var ignoredTaskTable = []reason{
	{"description", "it only documents the task"},
	{"tags", "they label tasks for turbo boundaries, which shinsoku does not run"},
}

var semanticFlags = []string{"affectedUsingTaskInputs", "filterUsingTasks", "globalConfiguration"}

func ignoredTop() []string { return keysOf(ignoredTopTable) }

func ignoredTask() []string { return keysOf(ignoredTaskTable) }

func rejectedTop() []string { return []string{"pipeline", "futureFlags"} }

func keysOf(t []reason) []string {
	out := make([]string, len(t))
	for i, r := range t {
		out[i] = r.key
	}
	return out
}

func ignoredKeys(top map[string]json.RawMessage) ([]string, error) {
	if top["pipeline"] != nil {
		return nil, errors.New(`pipeline was renamed tasks in Turborepo 2 (fix: rename the key to "tasks")`)
	}
	var out []string
	if raw := top["futureFlags"]; raw != nil {
		var flags map[string]json.RawMessage
		if err := json.Unmarshal(raw, &flags); err != nil {
			return nil, errors.New("futureFlags must be a JSON object")
		}
		names := slices.Sorted(maps.Keys(flags))
		for _, name := range names {
			if slices.Contains(semanticFlags, name) {
				return nil, fmt.Errorf("futureFlags %s changes how Turborepo resolves tasks, and shinsoku does not implement it (fix: remove the flag, or run turbo)", name)
			}
		}
		if len(names) > 0 {
			out = append(out, fmt.Sprintf("futureFlags %s are ignored: they do not change how shinsoku resolves tasks", strings.Join(names, ", ")))
		}
	}
	for _, r := range ignoredTopTable {
		if top[r.key] != nil {
			out = append(out, fmt.Sprintf("key %s is ignored: %s", r.key, r.why))
		}
	}
	return out, nil
}

func ignoredTaskKeys(id string, raw json.RawMessage) []string {
	fields, _, err := object(raw, "", nil, "")
	if err != nil {
		return nil
	}
	var out []string
	for _, r := range ignoredTaskTable {
		if fields[r.key] != nil {
			out = append(out, fmt.Sprintf("task %q key %s is ignored: %s", id, r.key, r.why))
		}
	}
	return out
}

// Turbo is the port.ConfigFormat of a turbo.json or turbo.jsonc at the project root: read as shinsoku.json is, never written.
type Turbo struct{ Name string }

// File implements port.ConfigFormat.
func (t Turbo) File() string { return t.Name }

// Parse implements port.ConfigFormat.
func (t Turbo) Parse(path string, data []byte) (port.Config, error) { return Parse(path, data) }

// Encode implements port.ConfigFormat; a turbo file is read, never written.
func (t Turbo) Encode(port.Config) ([]byte, error) {
	return nil, fmt.Errorf("%s is read and never written (fix: run shinsoku init to write shinsoku.yml or shinsoku.json): %w", t.Name, port.ErrInvalid)
}

// Starter implements port.ConfigFormat with the shinsoku.json starter.
func (t Turbo) Starter() []byte { return Starter() }

var packageKeys = []string{"$schema", "extends", "tasks", "tags"}

var appendable = []string{"dependsOn", "env", "inputs", "outputs", "passThroughEnv", "with", "tags"}

// ExtendsToken is the first entry of a package task array that appends to the root array instead of replacing it.
const ExtendsToken = "$TURBO_EXTENDS$"

// PackageConfig is what a package turbo.json makes of the root tasks: the tasks it defines or overrides, resolved
// against the root, and the tasks it excludes with "extends": false.
type PackageConfig struct {
	Tasks   map[string]port.Step
	Without []string
	Notices []string
}

// PackageTasks resolves the package turbo.json in pkg, named pkgPath in messages, against the root file's tasks.
func PackageTasks(root []byte, pkgPath string, pkg []byte) (PackageConfig, error) {
	cfg, err := packageTasks(root, pkg)
	if err != nil {
		return PackageConfig{}, fmt.Errorf("%s: %w", pkgPath, invalidError{err})
	}
	for i, n := range cfg.Notices {
		cfg.Notices[i] = pkgPath + ": " + n
	}
	return cfg, nil
}

func packageTasks(root, pkg []byte) (PackageConfig, error) {
	d, err := read(root)
	if err != nil {
		return PackageConfig{}, fmt.Errorf("the root file: %w", err)
	}
	pkg, err = stripJSONC(pkg)
	if err != nil {
		return PackageConfig{}, err
	}
	top, _, err := object(pkg, "the file", packageKeys, "a package file takes $schema, extends, tasks and tags; every other key is set in the root file")
	if err != nil {
		return PackageConfig{}, err
	}
	var extends []string
	if err := decode(top["extends"], &extends, "extends", `["//"]`); err != nil || len(extends) == 0 {
		return PackageConfig{}, errors.New(`a package turbo.json must extend the root (fix: add "extends": ["//"])`)
	}
	if extends[0] != "//" || len(extends) > 1 {
		return PackageConfig{}, fmt.Errorf("extends is %q, and shinsoku extends only the root (fix: write \"extends\": [\"//\"])", extends)
	}
	cfg := PackageConfig{Tasks: map[string]port.Step{}}
	if top["tags"] != nil {
		cfg.Notices = append(cfg.Notices, "key tags is ignored: they label packages for turbo boundaries, which shinsoku does not run")
	}
	if top["tasks"] == nil {
		return cfg, nil
	}
	tasks, order, err := object(top["tasks"], "tasks", nil, "")
	if err != nil {
		return PackageConfig{}, err
	}
	for _, id := range order {
		if strings.Contains(id, "#") {
			return PackageConfig{}, fmt.Errorf("task %q names a package, and a package file configures its own package's tasks (fix: write %q)", id, id[strings.Index(id, "#")+1:])
		}
		merged, without, err := mergeTask(id, d.tasks[id], tasks[id])
		if err != nil {
			return PackageConfig{}, err
		}
		if without {
			cfg.Without = append(cfg.Without, id)
			continue
		}
		step, err := d.step(id, merged)
		if err != nil {
			return PackageConfig{}, err
		}
		cfg.Tasks[id] = step
	}
	return cfg, nil
}

func mergeTask(id string, rootRaw, pkgRaw json.RawMessage) (json.RawMessage, bool, error) {
	where := fmt.Sprintf("task %q", id)
	own, _, err := object(pkgRaw, where, append([]string{"extends"}, slices.Concat(taskKeys, ignoredTask())...), "a task takes "+taskFix+", and extends")
	if err != nil {
		return nil, false, err
	}
	inherit := rootRaw != nil
	if raw := own["extends"]; raw != nil {
		var on bool
		if err := json.Unmarshal(raw, &on); err != nil {
			return nil, false, fmt.Errorf("%s extends must be true or false", where)
		}
		if !on {
			delete(own, "extends")
			if len(own) == 0 {
				return nil, true, nil
			}
			inherit = false
		}
		delete(own, "extends")
	}
	merged := map[string]json.RawMessage{}
	if inherit {
		base, _, err := object(rootRaw, where, nil, "")
		if err != nil {
			return nil, false, err
		}
		for k, v := range base {
			merged[k] = v
		}
	}
	for k, v := range own {
		val, err := mergeValue(where+" "+k, k, merged[k], v)
		if err != nil {
			return nil, false, err
		}
		merged[k] = val
	}
	out, err := json.Marshal(merged)
	return out, false, err
}

func mergeValue(where, key string, base, own json.RawMessage) (json.RawMessage, error) {
	if !bytes.HasPrefix(bytes.TrimSpace(own), []byte("[")) {
		return own, nil
	}
	var list []json.RawMessage
	if err := json.Unmarshal(own, &list); err != nil {
		return nil, fmt.Errorf("%s: %w", where, err)
	}
	at := slices.IndexFunc(list, func(e json.RawMessage) bool { return bytes.Equal(e, []byte(`"`+ExtendsToken+`"`)) })
	switch {
	case at < 0:
		return own, nil
	case at > 0 || !slices.Contains(appendable, key):
		return nil, fmt.Errorf("%s holds %s, which must be the first entry of dependsOn, env, inputs, outputs, passThroughEnv or with (fix: move it to the front)", where, ExtendsToken)
	}
	var head []json.RawMessage
	if base != nil {
		if err := json.Unmarshal(base, &head); err != nil {
			return nil, fmt.Errorf("%s: the root value is not a list", where)
		}
	}
	return json.Marshal(append(head, list[1:]...))
}
