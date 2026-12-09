package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/config/jsonfile"
	"github.com/versatile-sh/shinsoku/core/filter"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/workspace"
)

type gqlNode interface {
	gqlType() string
	field(ctx context.Context, x *gqlExec, name string, args map[string]any) (any, error)
}

type gqlMap struct {
	keys []string
	vals map[string]any
}

func newGQLMap() *gqlMap { return &gqlMap{vals: map[string]any{}} }

func (m *gqlMap) set(k string, v any) {
	if _, ok := m.vals[k]; !ok {
		m.keys = append(m.keys, k)
	}
	m.vals[k] = v
}

func (m *gqlMap) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range m.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		key, err := json.Marshal(k)
		if err != nil {
			return nil, err
		}
		val, err := json.Marshal(m.vals[k])
		if err != nil {
			return nil, err
		}
		b.Write(key)
		b.WriteByte(':')
		b.Write(val)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

type gqlExec struct {
	env    Env
	gate   string
	stderr io.Writer
	vars   map[string]any
	loaded bool
	g      port.Gate
	w      port.Workspace
	hasWS  bool
	byID   map[string]port.Step
	byPkg  map[string]port.Package
}

type gqlResponse struct {
	Data   any        `json:"data"`
	Errors []gqlError `json:"errors,omitempty"`
}

func (x *gqlExec) load() error {
	if x.loaded {
		return nil
	}
	cfg, err := loadConfig(x.env)
	if err != nil {
		return err
	}
	if x.g, err = pickGate(cfg, x.gate); err != nil {
		return err
	}
	if x.w, x.hasWS, err = x.env.Registry.Workspace.Workspace(x.env.Dir); err != nil {
		return err
	}
	x.byID, x.byPkg = map[string]port.Step{}, map[string]port.Package{}
	for _, s := range x.g.Steps {
		x.byID[s.ID] = s
	}
	for _, p := range x.w.Packages {
		x.byPkg[p.Name] = p
	}
	x.loaded = true
	return nil
}

func (x *gqlExec) workspace(field string) error {
	if err := x.load(); err != nil {
		return err
	}
	if !x.hasWS {
		return badUsage(fmt.Sprintf("%s reads workspace packages and %s holds no JS workspace (fix: run from the workspace root)", field, x.env.Dir))
	}
	return nil
}

func runGraphQL(ctx context.Context, x *gqlExec, src string, raw map[string]any) gqlResponse {
	doc, err := parseGraphQL(src)
	if err != nil {
		return gqlResponse{Errors: []gqlError{asGQLError(err, nil)}}
	}
	if x.vars, err = gqlVariables(doc.vars, raw); err != nil {
		return gqlResponse{Errors: []gqlError{asGQLError(err, nil)}}
	}
	declared := map[string]bool{}
	for _, d := range doc.vars {
		declared[d.name] = true
	}
	if err := gqlValidate(gqlTypeQuery, doc.sel, declared); err != nil {
		return gqlResponse{Errors: []gqlError{asGQLError(err, nil)}}
	}
	data, err := x.object(ctx, gqlRoot{}, doc.sel, nil)
	if err != nil {
		return gqlResponse{Data: nil, Errors: []gqlError{asGQLError(err, nil)}}
	}
	return gqlResponse{Data: data}
}

func asGQLError(err error, path []any) gqlError {
	var g gqlError
	if errors.As(err, &g) {
		return g
	}
	var u usageError
	if errors.As(err, &u) {
		return gqlError{Message: u.msg, Path: path}
	}
	return gqlError{Message: err.Error(), Path: path}
}

func gqlVariables(defs []gqlVarDef, raw map[string]any) (map[string]any, error) {
	out := map[string]any{}
	declared := map[string]bool{}
	for _, d := range defs {
		declared[d.name] = true
		v, ok := raw[d.name]
		switch {
		case ok:
			out[d.name] = v
		case d.def != nil:
			dv, err := gqlResolve(*d.def, nil)
			if err != nil {
				return nil, err
			}
			out[d.name] = dv
		case d.required:
			return nil, gqlError{Message: fmt.Sprintf("variable $%s of type %s! has no value (fix: give it in --variables)", d.name, d.typ)}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(raw)) {
		if !declared[name] {
			return nil, gqlError{Message: fmt.Sprintf("--variables gives %q, which the query does not declare", name)}
		}
	}
	return out, nil
}

func gqlResolve(v gqlValue, vars map[string]any) (any, error) {
	switch v.kind {
	case gqlVariable:
		val, ok := vars[v.text]
		if !ok && vars == nil {
			return nil, gqlError{Message: "a default value cannot use a variable", Locations: []gqlLocation{v.loc}}
		}
		return val, nil
	case gqlEnum:
		return v.text, nil
	case gqlList:
		out := make([]any, 0, len(v.list))
		for _, item := range v.list {
			r, err := gqlResolve(item, vars)
			if err != nil {
				return nil, err
			}
			out = append(out, r)
		}
		return out, nil
	case gqlObject:
		out := map[string]any{}
		for _, f := range v.obj {
			r, err := gqlResolve(f.value, vars)
			if err != nil {
				return nil, err
			}
			out[f.name] = r
		}
		return out, nil
	}
	return v.value, nil
}

func gqlUsedVariables(v gqlValue, used map[string]gqlLocation) {
	switch v.kind {
	case gqlVariable:
		used[v.text] = v.loc
	case gqlList:
		for _, item := range v.list {
			gqlUsedVariables(item, used)
		}
	case gqlObject:
		for _, f := range v.obj {
			gqlUsedVariables(f.value, used)
		}
	}
}

func gqlValidate(typ string, sel []gqlSelection, declared map[string]bool) error {
	t, _ := gqlTypeOf(typ)
	for _, s := range sel {
		if s.fragment {
			if _, ok := gqlTypeOf(s.onType); !ok {
				return gqlError{Message: fmt.Sprintf("unknown type %s", s.onType), Locations: []gqlLocation{s.loc}}
			}
			if s.onType != typ && !slices.Contains(t.union, s.onType) {
				return gqlError{Message: fmt.Sprintf("a fragment on %s can never apply to %s", s.onType, typ), Locations: []gqlLocation{s.loc}}
			}
			if err := gqlValidate(s.onType, s.sel, declared); err != nil {
				return err
			}
			continue
		}
		if s.name == "__typename" {
			if len(s.args) > 0 || s.sel != nil {
				return gqlError{Message: "__typename takes no arguments and no selection", Locations: []gqlLocation{s.loc}}
			}
			continue
		}
		if len(t.union) > 0 {
			return gqlError{Message: fmt.Sprintf("%s is a union: select __typename or use ... on %s { }", typ, t.union[0]), Locations: []gqlLocation{s.loc}}
		}
		f, ok := gqlFieldOf(typ, s.name)
		if !ok {
			return gqlError{Message: fmt.Sprintf("type %s has no field %q (fields: %s)", typ, s.name, fieldNames(t)), Locations: []gqlLocation{s.loc}}
		}
		if err := gqlValidateArgs(typ, f, s, declared); err != nil {
			return err
		}
		inner := strings.Trim(f.typ, "[]!")
		_, object := gqlTypeOf(inner)
		switch {
		case object && s.sel == nil:
			return gqlError{Message: fmt.Sprintf("field %s of type %s needs a selection of its fields", s.name, f.typ), Locations: []gqlLocation{s.loc}}
		case !object && s.sel != nil:
			return gqlError{Message: fmt.Sprintf("field %s is a %s and takes no selection", s.name, f.typ), Locations: []gqlLocation{s.loc}}
		case object:
			if err := gqlValidate(inner, s.sel, declared); err != nil {
				return err
			}
		}
	}
	return nil
}

func fieldNames(t gqlTypeDef) string {
	names := make([]string, len(t.fields))
	for i, f := range t.fields {
		names[i] = f.name
	}
	return strings.Join(names, ", ")
}

func gqlValidateArgs(typ string, f gqlFieldDef, s gqlSelection, declared map[string]bool) error {
	given := map[string]bool{}
	for _, a := range s.args {
		if !slices.ContainsFunc(f.args, func(d gqlArgDef) bool { return d.name == a.name }) {
			return gqlError{Message: fmt.Sprintf("field %s.%s has no argument %q", typ, f.name, a.name), Locations: []gqlLocation{a.value.loc}}
		}
		used := map[string]gqlLocation{}
		gqlUsedVariables(a.value, used)
		for name, loc := range used {
			if !declared[name] {
				return gqlError{Message: fmt.Sprintf("variable $%s is not defined by the query", name), Locations: []gqlLocation{loc}}
			}
		}
		given[a.name] = true
	}
	for _, d := range f.args {
		if strings.HasSuffix(d.typ, "!") && !given[d.name] {
			return gqlError{Message: fmt.Sprintf("field %s.%s needs the argument %s: %s", typ, f.name, d.name, d.typ), Locations: []gqlLocation{s.loc}}
		}
	}
	return nil
}

func (x *gqlExec) args(typ string, s gqlSelection) (map[string]any, error) {
	f, _ := gqlFieldOf(typ, s.name)
	out := map[string]any{}
	for _, a := range s.args {
		v, err := gqlResolve(a.value, x.vars)
		if err != nil {
			return nil, err
		}
		d := f.args[slices.IndexFunc(f.args, func(d gqlArgDef) bool { return d.name == a.name })]
		if v, err = gqlCoerce(v, d.typ); err != nil {
			return nil, gqlError{Message: fmt.Sprintf("argument %s of %s.%s: %v", a.name, typ, s.name, err), Locations: []gqlLocation{a.value.loc}}
		}
		if v != nil {
			out[a.name] = v
		}
	}
	for _, d := range f.args {
		if _, ok := out[d.name]; !ok && strings.HasSuffix(d.typ, "!") {
			return nil, gqlError{Message: fmt.Sprintf("argument %s of %s.%s is %s and cannot be null", d.name, typ, s.name, d.typ), Locations: []gqlLocation{s.loc}}
		}
	}
	return out, nil
}

func gqlCoerce(v any, typ string) (any, error) {
	if v == nil {
		return nil, nil
	}
	base := strings.TrimSuffix(typ, "!")
	if strings.HasPrefix(base, "[") {
		items, ok := v.([]any)
		if !ok {
			items = []any{v}
		}
		out := make([]string, 0, len(items))
		for _, item := range items {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("want %s, got %v", typ, v)
			}
			out = append(out, s)
		}
		return out, nil
	}
	s, ok := v.(string)
	if !ok {
		return nil, fmt.Errorf("want %s, got %v", typ, v)
	}
	return s, nil
}

func (x *gqlExec) object(ctx context.Context, n gqlNode, sel []gqlSelection, path []any) (*gqlMap, error) {
	out := newGQLMap()
	if err := x.fill(ctx, out, n, sel, path); err != nil {
		return nil, err
	}
	return out, nil
}

func (x *gqlExec) fill(ctx context.Context, out *gqlMap, n gqlNode, sel []gqlSelection, path []any) error {
	for _, s := range sel {
		if s.fragment {
			if s.onType == n.gqlType() {
				if err := x.fill(ctx, out, n, s.sel, path); err != nil {
					return err
				}
			}
			continue
		}
		at := append(slices.Clip(path), s.key())
		if s.name == "__typename" {
			out.set(s.key(), n.gqlType())
			continue
		}
		args, err := x.args(n.gqlType(), s)
		if err != nil {
			return err
		}
		v, err := n.field(ctx, x, s.name, args)
		if err != nil {
			e := asGQLError(err, at)
			if len(e.Locations) == 0 {
				e.Locations = []gqlLocation{s.loc}
			}
			e.Path = at
			return e
		}
		done, err := x.complete(ctx, v, s, at)
		if err != nil {
			return err
		}
		out.set(s.key(), done)
	}
	return nil
}

func (x *gqlExec) complete(ctx context.Context, v any, s gqlSelection, path []any) (any, error) {
	switch v := v.(type) {
	case gqlNode:
		return x.object(ctx, v, s.sel, path)
	case []gqlNode:
		out := make([]any, len(v))
		for i, item := range v {
			m, err := x.object(ctx, item, s.sel, append(slices.Clip(path), i))
			if err != nil {
				return nil, err
			}
			out[i] = m
		}
		return out, nil
	case []string:
		if v == nil {
			return []string{}, nil
		}
	}
	return v, nil
}

type gqlRoot struct{}

func (gqlRoot) gqlType() string { return gqlTypeQuery }

func (gqlRoot) field(ctx context.Context, x *gqlExec, name string, args map[string]any) (any, error) {
	switch name {
	case "packages":
		if err := x.workspace(name); err != nil {
			return nil, err
		}
		items := make([]gqlNode, 0, len(x.w.Packages))
		for _, p := range x.w.Packages {
			items = append(items, gqlPackage{p: p})
		}
		return gqlArray{typ: gqlTypePkgs, items: items}, nil
	case "package":
		if err := x.workspace(name); err != nil {
			return nil, err
		}
		p, ok := x.byPkg[args["name"].(string)]
		if !ok {
			return nil, nil
		}
		return gqlPackage{p: p}, nil
	case "affectedPackages", "affectedTasks":
		return x.affected(ctx, name, args)
	case "globalEnvironment":
		env, pass, err := globalEnv(x.env)
		if err != nil {
			return nil, err
		}
		return gqlEnv{env: env, pass: pass}, nil
	}
	return nil, fmt.Errorf("no field %s", name)
}

func (x *gqlExec) affected(ctx context.Context, name string, args map[string]any) (any, error) {
	if err := x.workspace(name); err != nil {
		return nil, err
	}
	env := x.env
	for key, arg := range map[string]string{"BASE": "base", "HEAD": "head"} {
		if ref, ok := args[arg].(string); ok && ref != "" {
			env.Environ = append(slices.Clip(env.Environ), "SHINSOKU_SCM_"+key+"="+ref)
		}
	}
	f := queryFlags{gate: x.gate, affected: true, tasks: name == "affectedTasks"}
	what := "affected"
	if f.tasks {
		what = "affected-tasks"
		f.names, _ = args["tasks"].([]string)
	}
	doc, err := runQuery(ctx, env, what, f, x.stderr)
	if err != nil {
		return nil, err
	}
	if !f.tasks {
		items := make([]gqlNode, 0, len(doc.Packages))
		for _, p := range doc.Packages {
			items = append(items, gqlPackage{p: x.byPkg[p.Name], reasons: p.Reasons})
		}
		return gqlArray{typ: gqlTypePkgs, items: items}, nil
	}
	items := make([]gqlNode, 0, len(doc.Tasks))
	for _, t := range doc.Tasks {
		items = append(items, gqlTask{s: x.byID[t.ID], reasons: t.Reasons})
	}
	return gqlArray{typ: gqlTypeTasks, items: items}, nil
}

func globalEnv(env Env) ([]string, []string, error) {
	found := present(env, env.Registry.Formats)
	if len(found) == 0 {
		found = present(env, env.Registry.Fallbacks)
	}
	if len(found) == 0 || !jsonConfig(found[0].File()) {
		return []string{}, []string{}, nil
	}
	name := found[0].File()
	data, err := os.ReadFile(env.file(name))
	if errors.Is(err, iofs.ErrNotExist) {
		return []string{}, []string{}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	e, pass, err := jsonfile.GlobalEnv(data)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", name, err)
	}
	return orEmpty(e), orEmpty(pass), nil
}

type gqlArray struct {
	typ   string
	items []gqlNode
}

func (a gqlArray) gqlType() string { return a.typ }

func (a gqlArray) field(_ context.Context, x *gqlExec, name string, _ map[string]any) (any, error) {
	switch name {
	case "items":
		return a.items, nil
	case "length", "count":
		return len(a.items), nil
	case "withDependencies":
		var ids []string
		for _, item := range a.items {
			ids = append(ids, item.(gqlTask).s.ID)
		}
		return x.tasksOf(x.closure(ids, true)), nil
	}
	return nil, fmt.Errorf("no field %s", name)
}

func (x *gqlExec) closure(ids []string, self bool) []string {
	seen := map[string]bool{}
	var out []string
	var walk func(id string, add bool)
	walk = func(id string, add bool) {
		if add {
			if seen[id] {
				return
			}
			seen[id] = true
			out = append(out, id)
		}
		for _, need := range x.byID[id].Needs {
			walk(need, true)
		}
	}
	for _, id := range ids {
		walk(id, self)
	}
	return out
}

func (x *gqlExec) tasksOf(ids []string) gqlArray {
	items := make([]gqlNode, 0, len(ids))
	for _, id := range ids {
		if s, ok := x.byID[id]; ok {
			items = append(items, gqlTask{s: s})
		}
	}
	return gqlArray{typ: gqlTypeTasks, items: items}
}

func (x *gqlExec) packagesOf(names []string) gqlArray {
	items := make([]gqlNode, 0, len(names))
	for _, n := range names {
		if p, ok := x.byPkg[n]; ok {
			items = append(items, gqlPackage{p: p})
		}
	}
	return gqlArray{typ: gqlTypePkgs, items: items}
}

type gqlPackage struct {
	p       port.Package
	reasons []filter.Reason
}

func (gqlPackage) gqlType() string { return gqlTypePackage }

func (p gqlPackage) field(_ context.Context, x *gqlExec, name string, _ map[string]any) (any, error) {
	switch name {
	case "name":
		return p.p.Name, nil
	case "path":
		return p.p.Dir, nil
	case "tasks":
		var ids []string
		for _, s := range x.g.Steps {
			if s.Package == p.p.Name {
				ids = append(ids, s.ID)
			}
		}
		return x.tasksOf(ids), nil
	case "directDependencies":
		return x.packagesOf(p.p.Deps), nil
	case "allDependencies":
		return x.packagesOf(workspace.Closure(x.w, p.p.Name)), nil
	case "directDependents":
		var names []string
		for _, other := range x.w.Packages {
			if slices.Contains(other.Deps, p.p.Name) {
				names = append(names, other.Name)
			}
		}
		return x.packagesOf(names), nil
	case "allDependents":
		return x.packagesOf(workspace.Dependents(x.w, p.p.Name)), nil
	case "reason":
		return reasonNode(p.reasons), nil
	}
	return nil, fmt.Errorf("no field %s", name)
}

type gqlTask struct {
	s       port.Step
	reasons []filter.Reason
}

func (gqlTask) gqlType() string { return gqlTypeTask }

func (t gqlTask) field(_ context.Context, x *gqlExec, name string, _ map[string]any) (any, error) {
	short := t.s.ID
	if _, task, ok := strings.Cut(t.s.ID, "#"); ok {
		short = task
	}
	switch name {
	case "name":
		return short, nil
	case "fullName":
		return t.s.ID, nil
	case "package":
		p, ok := x.byPkg[t.s.Package]
		if !ok {
			return nil, nil
		}
		return gqlPackage{p: p}, nil
	case "script":
		if script, ok := x.byPkg[t.s.Package].Scripts[short]; ok {
			return script, nil
		}
		return nil, nil
	case "command":
		if len(t.s.Run) == 0 {
			return nil, nil
		}
		return strings.Join(t.s.Run, " && "), nil
	case "directDependencies":
		return x.tasksOf(t.s.Needs), nil
	case "allDependencies":
		return x.tasksOf(x.closure([]string{t.s.ID}, false)), nil
	case "withDependencies":
		return x.tasksOf(x.closure([]string{t.s.ID}, true)), nil
	case "environment":
		return gqlEnv{env: slices.Concat(t.s.Declared, slices.Sorted(maps.Keys(t.s.Env))), pass: t.s.PassThrough}, nil
	case "tags":
		return orEmpty(t.s.Tags), nil
	case "inputs":
		return orEmpty(t.s.Inputs), nil
	case "outputs":
		return orEmpty(t.s.Outputs), nil
	case "cache":
		return !t.s.NoCache && !t.s.Persistent, nil
	case "persistent":
		return t.s.Persistent, nil
	case "reason":
		return reasonNode(t.reasons), nil
	}
	return nil, fmt.Errorf("no field %s", name)
}

type gqlEnv struct{ env, pass []string }

func (gqlEnv) gqlType() string { return gqlTypeEnv }

func (e gqlEnv) field(_ context.Context, _ *gqlExec, name string, _ map[string]any) (any, error) {
	switch name {
	case "env":
		return orEmpty(e.env), nil
	case "passThroughEnv":
		return orEmpty(e.pass), nil
	}
	return nil, fmt.Errorf("no field %s", name)
}

type gqlReason struct{ r filter.Reason }

func reasonNode(reasons []filter.Reason) gqlNode {
	if len(reasons) == 0 {
		return nil
	}
	return gqlReason{r: reasons[0]}
}

func (r gqlReason) gqlType() string {
	switch r.r.Kind {
	case filter.ReasonFile:
		return gqlFileChanged
	case filter.ReasonGlobal:
		return gqlGlobalDeps
	case filter.ReasonLockfile:
		return gqlLockfile
	case filter.ReasonDependency:
		return gqlDependency
	}
	return gqlScmError
}

func (r gqlReason) field(_ context.Context, _ *gqlExec, name string, _ map[string]any) (any, error) {
	switch name {
	case "filePath":
		return r.r.File, nil
	case "detail", "message":
		return r.r.Detail, nil
	case "dependencyName":
		return r.r.Package, nil
	case "path":
		return orEmpty(r.r.Path), nil
	}
	return nil, fmt.Errorf("no field %s", name)
}
