package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/versatile-sh/shinsoku/artifact"
	"github.com/versatile-sh/shinsoku/cache/remote"
	"github.com/versatile-sh/shinsoku/core/affect"
	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/core/envpat"
	"github.com/versatile-sh/shinsoku/core/plan"
	"github.com/versatile-sh/shinsoku/fingerprint"
	"github.com/versatile-sh/shinsoku/gitrepo"
	"github.com/versatile-sh/shinsoku/golist"
	"github.com/versatile-sh/shinsoku/lockfile"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
	"github.com/versatile-sh/shinsoku/store/fs"
)

var goTools = []string{
	"go version",
	"go env GOVERSION GOOS GOARCH GOAMD64 GOARM GOARM64 GO386 GOEXPERIMENT GOFIPS140 CGO_ENABLED CC CXX CGO_CFLAGS CGO_CPPFLAGS CGO_CXXFLAGS CGO_LDFLAGS GOFLAGS GOTOOLCHAIN GOWORK GOMOD GO111MODULE GODEBUG",
}

const logTail = 20

type cacheSpec struct {
	full port.Gate
	cfg  port.CacheConfig
	mode cache.Mode
	save bool

	remote  *remote.Client
	access  cache.Sources
	workers int
	prof    *profiler
	perms   bool
	why     bool
}

func (s *cacheSpec) keyID() string {
	if s.remote == nil {
		return ""
	}
	return remote.KeyID(s.remote.SignKey)
}

func newCacheSpec(g port.Gate, o runOptions) *cacheSpec {
	if g.Cache == nil || o.noCache || o.sources == (cache.Sources{}) {
		return nil
	}
	cfg := *g.Cache
	if o.cacheDir != "" {
		cfg.Dir = o.cacheDir
	}
	if o.env.maxAge > 0 {
		cfg.MaxAge = o.env.maxAge
	}
	if o.env.maxSize > 0 {
		cfg.MaxSize = o.env.maxSize
	}
	read := o.sources.Local.Read || o.sources.Remote.Read
	return &cacheSpec{full: g, cfg: cfg, save: o.sources.Local.Write || o.sources.Remote.Write, mode: cache.Mode{Read: read && !o.force, Agreements: g.Cache.Agreements}, remote: o.remote, access: o.sources, workers: o.workers, why: o.why}
}

func (env Env) specStore(ctx context.Context, spec *cacheSpec) (port.Cache, error) {
	store, err := env.cacheStore(spec.cfg)
	if err != nil || spec.remote == nil {
		return store, err
	}
	local, ok := store.(remote.Local)
	if !ok {
		return store, nil
	}
	return &remote.Tier{Context: func() context.Context { return ctx }, Now: env.Now, Scratch: filepath.Join(env.cacheRoot(spec.cfg), ".remote"), Local: local, Client: spec.remote, LocalRead: spec.access.Local.Read, Read: spec.access.Remote.Read, Write: spec.access.Remote.Write}, nil
}

func drainRemote(store port.Cache, w io.Writer) {
	if t, ok := store.(*remote.Tier); ok {
		_, _ = io.WriteString(w, t.Drain())
	}
}

func (env Env) cacheStore(cfg port.CacheConfig) (port.Cache, error) {
	name := cfg.Store
	if name == "" {
		name = "fs"
	}
	open, ok := env.Registry.Caches[name]
	if !ok {
		return nil, badUsage(fmt.Sprintf("unknown cache store %q, known: %s", name, strings.Join(slices.Sorted(maps.Keys(env.Registry.Caches)), ", ")))
	}
	return open(env.cacheRoot(cfg)), nil
}

func (env Env) cacheRoot(cfg port.CacheConfig) string {
	switch {
	case cfg.Dir == "":
		return filepath.Join(env.cache(), "shinsoku", "results", projectKey(env.Dir))
	case filepath.IsAbs(cfg.Dir):
		return filepath.Clean(cfg.Dir)
	}
	return filepath.Join(env.Dir, cfg.Dir)
}

func (env Env) cacheLedger() fs.CacheLedger {
	return fs.CacheLedger{Path: filepath.Join(env.Dir, stateDir, "cache", "ledger.jsonl")}
}

type keyer struct {
	env        Env
	spec       *cacheSpec
	dirty      bool
	mu         sync.Mutex
	tracked    map[string]string
	tools      map[string]cache.Tool
	lists      map[string]golist.Closure
	closures   map[string]string
	closureErr error
	closed     bool
	memo       *fingerprint.Memo
	kept       func() []string
	listed     []string
	listedErr  error
	haveListed bool
	always     []cache.File
	haveAlways bool
}

func (k *keyer) original(id string) port.Step {
	for _, s := range k.spec.full.Steps {
		if s.ID == id {
			return s
		}
	}
	return port.Step{ID: id}
}

func usesGo(s port.Step) bool { return s.Go != nil }

func goOptions(s port.Step) ([]string, string) {
	if s.Go == nil {
		return nil, ""
	}
	patterns := s.Go.Packages
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	return patterns, s.Go.Flags
}

func sourced(s port.Step) bool {
	return len(s.Inputs) > 0 || s.DefaultInputs || usesGo(s) || len(s.Deferred) > 0
}

func (k *keyer) alwaysGlobs() []string {
	out := slices.DeleteFunc(slices.Clone(affect.DefaultAlways), func(g string) bool { return g == "shinsoku.yml" || g == "shinsoku.json" })
	return append(out, k.spec.full.Always...)
}

func (k *keyer) ingredients(ctx context.Context, def port.Step, command, units []string, needs []cache.Need) (cache.Ingredients, error) {
	in := cache.Ingredients{Definition: fingerprint.Definition(def), Command: command, Dir: def.Dir, Env: def.Env, Isolate: def.Isolate, Needs: needs, Units: units}
	if in.Definition == "" {
		return in, errors.New("its definition cannot be encoded")
	}
	tree := fingerprint.Tree{Root: k.env.Dir, Memo: k.memo}
	if def.Isolate == port.IsolateWorktree {
		if k.dirty {
			return in, errors.New("isolate: worktree runs HEAD, and the tree has uncommitted changes the key would hash")
		}
		tracked, err := k.trackedFiles(ctx)
		if err != nil {
			return in, err
		}
		tree.Tracked = tracked
	}
	var err error
	if in.Inputs, err = k.inputFiles(ctx, tree, def); err != nil {
		return in, fmt.Errorf("inputs: %w", err)
	}
	if in.Inputs, err = withDeferred(tree, def, in.Inputs); err != nil {
		return in, fmt.Errorf("jit inputs: %w", err)
	}
	if in.Always, err = k.alwaysFiles(tree); err != nil {
		return in, fmt.Errorf("always: %w", err)
	}
	if k.spec.perms {
		in.Inputs, in.Always = k.withPermissions(in.Inputs), k.withPermissions(in.Always)
	}
	tools := slices.Clone(k.spec.full.Tools)
	if usesGo(def) {
		tools = append(tools, goTools...)
		patterns, flags := goOptions(def)
		c, err := k.closure(ctx, def, patterns, flags)
		if err != nil {
			return in, err
		}
		files, modules, err := tree.Go(def.Dir, c.For(units))
		if err != nil {
			return in, fmt.Errorf("go files: %w", err)
		}
		in.Inputs, in.Modules = append(in.Inputs, files...), modules
	}
	for _, t := range tools {
		tool, err := k.tool(ctx, def, t)
		if err != nil {
			return in, err
		}
		in.Tools = append(in.Tools, tool)
	}
	in.Inherited = k.inherited(def)
	ext, err := k.externalDigest(def)
	if err != nil {
		return in, err
	}
	in.External = ext
	return in, nil
}

func withDeferred(tree fingerprint.Tree, def port.Step, files []cache.File) ([]cache.File, error) {
	if len(def.Deferred) == 0 {
		return files, nil
	}
	seen := map[string]bool{}
	for _, f := range files {
		seen[f.Path] = true
	}
	for _, d := range def.Deferred {
		more, err := deferredFiles(tree, d)
		if err != nil {
			return nil, err
		}
		for _, f := range more {
			if !seen[f.Path] {
				seen[f.Path] = true
				files = append(files, f)
			}
		}
	}
	slices.SortFunc(files, func(a, b cache.File) int { return strings.Compare(a.Path, b.Path) })
	return files, nil
}

func deferredFiles(tree fingerprint.Tree, d port.DeferredInput) ([]cache.File, error) {
	files, err := tree.Files(d.Globs)
	if err != nil || d.Mode != port.DeferDependencyOutputs {
		return files, err
	}
	outputs, err := tree.Files(d.Outputs)
	if err != nil {
		return nil, err
	}
	written := make(map[string]bool, len(outputs))
	for _, f := range outputs {
		written[f.Path] = true
	}
	return slices.DeleteFunc(files, func(f cache.File) bool { return !written[f.Path] }), nil
}

func (k *keyer) withPermissions(files []cache.File) []cache.File {
	out := make([]cache.File, len(files))
	for i, f := range files {
		out[i] = f
		if info, err := os.Lstat(filepath.Join(k.env.Dir, filepath.FromSlash(f.Path))); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			out[i].Digest += "+x"
		}
	}
	return out
}

func (k *keyer) alwaysFiles(tree fingerprint.Tree) ([]cache.File, error) {
	if k.memo == nil || tree.Tracked != nil {
		return tree.Files(k.alwaysGlobs())
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.haveAlways {
		files, err := tree.Files(k.alwaysGlobs())
		if err != nil {
			return nil, err
		}
		k.always, k.haveAlways = files, true
	}
	return k.always, nil
}

func (k *keyer) inherited(def port.Step) []string {
	if len(def.Declared) == 0 {
		return nil
	}
	return envpat.Without(fingerprint.Unset(envpat.Declared(k.keptEnv(), def.Declared), def.Env), def.PassThrough)
}

func (k *keyer) externalDigest(def port.Step) (string, error) {
	if def.Package == "" {
		return "", nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.closed {
		k.closures, k.closureErr = k.loadClosures()
		k.closed = true
	}
	if k.closureErr != nil {
		return "", k.closureErr
	}
	return k.closures[def.Package], nil
}

func (k *keyer) loadClosures() (map[string]string, error) {
	if k.env.Registry.Workspace == nil {
		return nil, errors.New("the step names a workspace package and no workspace reader is configured")
	}
	w, ok, err := k.env.Registry.Workspace.Workspace(k.env.Dir)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("the step names a workspace package and the project is not a JS workspace (fix: run from the workspace root)")
	}
	return lockfile.Closures(k.env.Dir, w.Manager, w)
}

func (k *keyer) keptEnv() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.keptEnvLocked()
}

func (k *keyer) keptEnvLocked() []string {
	if k.kept == nil {
		k.kept = sync.OnceValue(func() []string { return fingerprint.Kept(k.env.Environ, k.spec.cfg.IgnoreEnv) })
	}
	return k.kept()
}

func (k *keyer) runner(env map[string]string) golist.Runner {
	r := k.env.Registry.Commands
	if e, ok := r.(envRunner); ok && len(env) > 0 {
		return e.WithEnv(env)
	}
	return r
}

type envRunner interface {
	WithEnv(env map[string]string) golist.Runner
}

func (k *keyer) closure(ctx context.Context, def port.Step, patterns []string, flags string) (golist.Closure, error) {
	id := strings.Join([]string{def.Dir, fingerprint.Definition(port.Step{Env: def.Env}), flags, strings.Join(patterns, "\x00")}, "\x01")
	k.mu.Lock()
	c, ok := k.lists[id]
	k.mu.Unlock()
	if ok {
		return c, nil
	}
	c, err := golist.ClosureOf(ctx, golist.WithBuildFlags(k.runner(def.Env), golist.BuildFlags(flags)), filepath.Join(k.env.Dir, def.Dir), patterns)
	if err != nil {
		return golist.Closure{}, err
	}
	k.mu.Lock()
	k.lists[id] = c
	k.mu.Unlock()
	return c, nil
}

func (k *keyer) tool(ctx context.Context, def port.Step, command string) (cache.Tool, error) {
	id := strings.Join([]string{command, def.Dir, fingerprint.Definition(port.Step{Env: def.Env})}, "\x01")
	k.mu.Lock()
	t, ok := k.tools[id]
	k.mu.Unlock()
	if ok {
		return t, nil
	}
	out, err := k.runner(def.Env).Run(ctx, filepath.Join(k.env.Dir, def.Dir), "sh", "-c", command)
	if err != nil {
		return cache.Tool{}, fmt.Errorf("tool %q: %w", command, err)
	}
	t = cache.Tool{Command: command, Digest: cache.Digest(out)}
	k.mu.Lock()
	k.tools[id] = t
	k.mu.Unlock()
	return t, nil
}

func (k *keyer) trackedFiles(ctx context.Context) (map[string]string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.tracked != nil {
		return k.tracked, nil
	}
	out, err := k.env.Registry.Commands.Run(ctx, k.env.Dir, "git", "ls-tree", "-r", "-z", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("list the files of HEAD: %w", err)
	}
	k.tracked = map[string]string{}
	for line := range strings.SplitSeq(string(out), "\x00") {
		if meta, p, ok := strings.Cut(line, "\t"); ok && p != "" {
			k.tracked[p] = meta
		}
	}
	return k.tracked, nil
}

func (k *keyer) inputFiles(ctx context.Context, tree fingerprint.Tree, def port.Step) ([]cache.File, error) {
	if !resolvesDefaults(def) {
		return tree.Files(def.Inputs)
	}
	var acc []cache.File
	index := map[string]int{}
	add := func(files []cache.File) {
		for _, f := range files {
			if i, ok := index[f.Path]; ok {
				acc[i] = f
				continue
			}
			index[f.Path] = len(acc)
			acc = append(acc, f)
		}
	}
	remove := func(glob string) error {
		p, err := affect.Compile([]string{strings.TrimPrefix(glob, "!")})
		if err != nil {
			return err
		}
		next := make([]cache.File, 0, len(acc))
		clear(index)
		for _, f := range acc {
			if ok, _ := p.Match(f.Path); ok {
				continue
			}
			index[f.Path] = len(next)
			next = append(next, f)
		}
		acc = next
		return nil
	}
	patterns := def.Inputs
	if def.DefaultInputs && !slices.Contains(patterns, port.TurboDefault) {
		patterns = slices.Concat([]string{port.TurboDefault}, patterns)
	}
	var defaults []cache.File
	var exclusions []string
	loaded := false
	for _, g := range patterns {
		body := g
		if strings.HasPrefix(body, "!"+port.TurboRoot) || strings.HasPrefix(body, port.TurboRoot) {
			neg := strings.HasPrefix(body, "!")
			body = strings.TrimPrefix(strings.TrimPrefix(body, "!"), port.TurboRoot)
			body = strings.TrimPrefix(body, "./")
			if neg {
				body = "!" + body
			}
		}
		switch {
		case g == port.TurboDefault:
			if !loaded {
				var err error
				defaults, err = k.defaultFiles(ctx, tree, def.Dir)
				if err != nil {
					return nil, err
				}
				loaded = true
			}
			add(defaults)
		case strings.HasPrefix(body, "!"):
			exclusions = append(exclusions, body)
		default:
			files, err := tree.Files([]string{body})
			if err != nil {
				return nil, err
			}
			add(files)
		}
	}
	for _, g := range exclusions {
		if err := remove(g); err != nil {
			return nil, err
		}
	}
	if def.Package != "" && !def.DefaultInputs && !slices.Contains(def.Inputs, port.TurboDefault) {
		files, err := tree.Paths([]string{packageManifest(def.Dir)})
		if err != nil {
			return nil, err
		}
		add(files)
	}
	if def.Package != "" {
		acc = slices.DeleteFunc(acc, func(f cache.File) bool { return rootLockfile(f.Path) })
	}
	if len(acc) == 0 {
		return nil, nil
	}
	slices.SortFunc(acc, func(a, b cache.File) int { return strings.Compare(a.Path, b.Path) })
	return acc, nil
}

func rootLockfile(p string) bool {
	switch p {
	case "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "bun.lock", "bun.lockb":
		return true
	}
	return false
}

func resolvesDefaults(def port.Step) bool {
	if def.DefaultInputs || slices.Contains(def.Inputs, port.TurboDefault) {
		return true
	}
	for _, g := range def.Inputs {
		if strings.Contains(g, "$TURBO_") {
			return true
		}
	}
	if def.Package == "" {
		return false
	}
	for _, g := range def.Inputs {
		if strings.HasPrefix(g, "!") {
			continue
		}
		if outsidePackage(def.Dir, g) {
			return true
		}
	}
	return false
}

func outsidePackage(dir, glob string) bool {
	if dir == "" || dir == "." {
		return false
	}
	body := strings.TrimPrefix(glob, "!")
	return body != dir && !strings.HasPrefix(body, dir+"/")
}

func packageManifest(dir string) string {
	if dir == "" || dir == "." {
		return "package.json"
	}
	return dir + "/package.json"
}

func (k *keyer) defaultFiles(ctx context.Context, tree fingerprint.Tree, dir string) ([]cache.File, error) {
	listed, err := k.worktreeFiles(ctx)
	if err != nil {
		return nil, err
	}
	return tree.Paths(filesUnder(listed, dir))
}

func filesUnder(sorted []string, dir string) []string {
	if dir == "" || dir == "." {
		return slices.DeleteFunc(slices.Clone(sorted), func(p string) bool { return p == ".." || strings.HasPrefix(p, "../") })
	}
	prefix := dir + "/"
	lo, _ := slices.BinarySearch(sorted, prefix)
	hi := lo + sort.Search(len(sorted)-lo, func(i int) bool { return !strings.HasPrefix(sorted[lo+i], prefix) })
	under := sorted[lo:hi:hi]
	if i, ok := slices.BinarySearch(sorted, dir); ok {
		return append(slices.Clip(under), sorted[i])
	}
	return under
}

func (k *keyer) worktreeFiles(ctx context.Context) ([]string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.haveListed {
		return k.listed, k.listedErr
	}
	k.listed, k.listedErr = gitrepo.Repo{}.WorktreeFiles(ctx, k.env.Dir, ".")
	slices.Sort(k.listed)
	k.haveListed = true
	return k.listed, k.listedErr
}

func resolvedInputs(ctx context.Context, root string, step port.Step) ([]cache.File, error) {
	k := &keyer{env: Env{Dir: root}}
	return k.inputFiles(ctx, fingerprint.Tree{Root: root}, step)
}

// ResolvedInputs returns the files hashed into the cache key of step at root, without running the step.
func ResolvedInputs(ctx context.Context, root string, step port.Step) ([]cache.File, error) {
	return resolvedInputs(ctx, root, step)
}

type prepared struct {
	keyed     map[string]cache.Keyed
	ingr      map[string]cache.Ingredients
	entries   map[string]port.CacheEntry
	decisions map[string]schema.CacheStep
	order     []schema.CacheStep
	defs      map[string]string
	streaks   map[string]int
	memo      *fingerprint.Memo
}

func prepare(ctx context.Context, k *keyer, store port.Cache, run port.Gate, writeOnly bool, warn io.Writer) (prepared, error) {
	p, err := prepareKeys(ctx, k, store, run, writeOnly, warn)
	if err != nil {
		return p, err
	}
	p.decide(run, k.spec.mode)
	return p, nil
}

func (p *prepared) decide(run port.Gate, mode cache.Mode) {
	p.order = cache.Decide(run, p.keyed, mode)
	for _, d := range p.order {
		p.decisions[d.ID] = d
	}
}

func prepareKeys(ctx context.Context, k *keyer, store port.Cache, run port.Gate, writeOnly bool, warn io.Writer) (prepared, error) {
	disk := fingerprint.OpenDigests(filepath.Join(k.env.Dir, stateDir, "cache", "digests"), k.env.Dir)
	k.memo = fingerprint.NewMemo(k.env.Now(), disk)
	defer func() {
		k.memo = nil
		k.always, k.haveAlways = nil, false
		_ = disk.Save()
	}()
	p := prepared{keyed: map[string]cache.Keyed{}, ingr: map[string]cache.Ingredients{}, entries: map[string]port.CacheEntry{}, decisions: map[string]schema.CacheStep{}, defs: map[string]string{}, memo: k.memo}
	fold, err := k.env.cacheLedger().Fold()
	if err != nil {
		return p, err
	}
	for _, s := range k.spec.full.Steps {
		p.defs[s.ID] = fingerprint.Definition(s)
	}
	p.streaks = fold.Streaks(k.spec.full.Name, p.defs)
	var order []port.Step
	for _, w := range plan.Waves(run) {
		order = append(order, w.Steps...)
	}
	for _, s := range order {
		def := k.original(s.ID)
		kd := keyedOf(def, p.streaks[s.ID])
		kd.Reason = cache.Uncacheable(k.spec.full, def, sourced(def), p.keyed)
		if why := cache.Deferral(def, p.keyed); kd.Reason == "" && why != "" {
			kd.Deferred, kd.Reason = true, why
		}
		if kd.Reason == "" {
			began := k.spec.prof.begin()
			in, err := k.ingredients(ctx, def, s.Run, nil, needKeys(def, p.keyed))
			k.spec.prof.end(s.ID, phaseHash, began)
			switch {
			case err != nil:
				kd.Reason = "cannot be hashed: " + err.Error()
			default:
				kd.Key = cache.Key(in)
				p.ingr[s.ID] = in
			}
		}
		if kd.Key != "" && !writeOnly && k.spec.mode.Read {
			if e, hit := lookup(store, k.spec, s.ID, &kd, warn); hit {
				p.entries[s.ID] = e
			}
		}
		p.keyed[s.ID] = kd
	}
	return p, nil
}

func keyedOf(def port.Step, streak int) cache.Keyed {
	return cache.Keyed{Streak: streak, Undeclared: len(def.Inputs) == 0 && !def.DefaultInputs && len(def.Deferred) == 0, NeedsFiles: len(def.Outputs) > 0}
}

func lookup(store port.Cache, spec *cacheSpec, id string, kd *cache.Keyed, warn io.Writer) (port.CacheEntry, bool) {
	e, hit, err := store.Get(kd.Key)
	if err != nil {
		fmt.Fprintf(warn, "cache    %s  the entry cannot be read, so it is a miss: %v\n", id, err)
		if spec.save {
			_, _ = store.Delete(kd.Key)
		}
	}
	if !hit || e.Version != port.CacheEntryVersion || (e.Remote && e.Step != id) {
		return port.CacheEntry{}, false
	}
	kd.Hit, kd.EntryTree, kd.Unverified = true, e.Tree, !e.TrustedUnder(spec.keyID())
	_, canRestore := store.(port.Artifacts)
	kd.Restorable = e.Restores && canRestore
	return e, true
}

func needKeys(def port.Step, keyed map[string]cache.Keyed) []cache.Need {
	out := make([]cache.Need, 0, len(def.Needs))
	for _, n := range def.Needs {
		out = append(out, cache.Need{ID: n, Key: keyed[n].Key})
	}
	return out
}

type part struct {
	logical  string
	key      string
	decision string
	reason   string
	entry    port.CacheEntry
	hit      bool
	streak   int
	start    time.Time
	late     *cache.Ingredients
	noStore  string
	verdict  string
	served   bool
	stored   bool
	describe []string
	before   map[string]artifact.Stamp
}

type resultCache struct {
	env     Env
	spec    *cacheSpec
	store   port.Cache
	keyer   *keyer
	pre     prepared
	start   *schema.Git
	run     string
	live    io.Writer
	mu      sync.Mutex
	units   map[string][]string
	parts   map[string]*part
	puts    map[string]port.CacheEntry
	staged  map[string]string
	checks  []schema.CacheCheck
	written atomic.Bool
	slots   chan struct{}
	seen    *fingerprint.Digests
	seenOne sync.Once
	began   time.Time
}

type earlyPrepare struct {
	store port.Cache
	k     *keyer
	pre   prepared
	warn  bytes.Buffer
	err   error
	done  chan struct{}
}

func startPrepare(ctx context.Context, env Env, spec *cacheSpec, run port.Gate, writeOnly, dirty bool) *earlyPrepare {
	e := &earlyPrepare{done: make(chan struct{})}
	go func() {
		defer close(e.done)
		if e.store, e.err = env.specStore(ctx, spec); e.err != nil {
			return
		}
		e.k = &keyer{env: env, spec: spec, dirty: dirty, tools: map[string]cache.Tool{}, lists: map[string]golist.Closure{}}
		e.pre, e.err = prepareKeys(ctx, e.k, e.store, run, writeOnly, &e.warn)
	}()
	return e
}

const replanned = "cache: a file or folder the keys read changed within 2 seconds of planning them, so they are planned again\n"

func openCache(ctx context.Context, env Env, spec *cacheSpec, run port.Gate, report schema.Report, writeOnly bool, live io.Writer, early *earlyPrepare) (*resultCache, error) {
	git := report.Git
	var warned []string
	if early != nil {
		<-early.done
		if early.err != nil || !early.pre.memo.Unchanged() {
			warned = strings.SplitAfter(early.warn.String(), "\n")
			if early.err == nil {
				warned = append(warned, replanned)
			}
			early = nil
		}
	}
	if early == nil {
		early = startPrepare(ctx, env, spec, run, writeOnly, git != nil && git.Dirty)
	}
	<-early.done
	if early.err != nil {
		return nil, early.err
	}
	store, k, pre := early.store, early.k, early.pre
	for _, line := range strings.SplitAfter(early.warn.String(), "\n") {
		if !slices.Contains(warned, line) {
			warned = append(warned, line)
		}
	}
	_, _ = io.WriteString(live, strings.Join(warned, ""))
	drainRemote(store, live)
	if git != nil {
		spec.mode.Tree = git.Tree
		k.dirty = git.Dirty
	}
	pre.decide(run, spec.mode)
	rc := &resultCache{env: env, spec: spec, store: store, keyer: k, pre: pre, start: git, run: report.Name, live: live, units: map[string][]string{}, parts: map[string]*part{}, puts: map[string]port.CacheEntry{}, staged: map[string]string{}, slots: slotsOf(spec.workers), began: env.Now()}
	mode := "write-only: passing results are stored, none is used"
	switch {
	case spec.mode.Read && !spec.save:
		mode = fmt.Sprintf("read-only: a hit is used after %d agreements in a row with real runs, and nothing is stored", spec.mode.Agreements)
	case spec.mode.Read:
		mode = fmt.Sprintf("read-write: a hit is used after %d agreements in a row with real runs", spec.mode.Agreements)
	}
	fmt.Fprintf(live, "cache: %s\n", mode)
	for _, d := range pre.order {
		fmt.Fprintf(live, "cache    %-11s %s  %s\n", d.Decision, d.ID, d.Reason)
	}
	return rc, nil
}

func (rc *resultCache) decide(ctx context.Context, step port.Step) *part {
	logicalID := step.ID
	kd := rc.pre.keyed[logicalID]
	pt := &part{logical: logicalID, streak: kd.Streak, start: rc.env.Now()}
	def := rc.keyer.original(logicalID)
	if kd.Deferred {
		return rc.decideLate(ctx, step, def, pt)
	}
	if kd.Key == "" {
		pt.decision, pt.reason = schema.CacheUncacheable, kd.Reason
		return pt
	}
	d := rc.pre.decisions[logicalID]
	pt.key, pt.decision, pt.reason, pt.describe = kd.Key, d.Decision, d.Reason, cache.Describe(rc.pre.ingr[logicalID])
	if d.Decision != schema.CacheServed {
		rc.snapshot(def, pt)
	}
	if e, ok := rc.pre.entries[logicalID]; ok {
		pt.entry, pt.hit = e, true
	}
	if rc.spec.why && !pt.hit {
		rc.why(pt, rc.pre.ingr[logicalID], def)
	}
	if len(def.Needs) > 0 && rc.written.Load() {
		in, err := rc.keyer.ingredients(ctx, def, step.Run, nil, needKeys(def, rc.pre.keyed))
		if err != nil || cache.Key(in) != kd.Key {
			pt.noStore = "its inputs changed after the run planned its key (a need wrote them), so its result is not stored"
			if pt.decision == schema.CacheServed {
				pt.decision, pt.reason = schema.CacheShadow, "the hit is not used: "+pt.noStore
			}
		}
	}
	return pt
}

func (rc *resultCache) decideLate(ctx context.Context, step, def port.Step, pt *part) *part {
	needs := make([]cache.Need, 0, len(def.Needs))
	rc.mu.Lock()
	for _, n := range def.Needs {
		key := rc.pre.keyed[n].Key
		if p, ok := rc.parts[n]; ok {
			key = p.key
		}
		needs = append(needs, cache.Need{ID: n, Key: key})
	}
	rc.mu.Unlock()
	for _, n := range needs {
		if n.Key == "" {
			pt.decision, pt.reason = schema.CacheUncacheable, fmt.Sprintf("it needs %s, which has no key", n.ID)
			return pt
		}
	}
	in, err := rc.keyer.ingredients(ctx, def, step.Run, nil, needs)
	if err != nil {
		pt.decision, pt.reason = schema.CacheUncacheable, "cannot be hashed: "+err.Error()
		return pt
	}
	late := keyedOf(def, pt.streak)
	late.Key = cache.Key(in)
	pt.key, pt.describe, pt.late = late.Key, cache.Describe(in), &in
	if rc.spec.mode.Read {
		pt.entry, pt.hit = lookup(rc.store, rc.spec, step.ID, &late, rc.live)
	}
	pt.decision, pt.reason = cache.Use(late, rc.spec.mode)
	if pt.decision != schema.CacheServed {
		rc.snapshot(def, pt)
	}
	if rc.spec.why && !pt.hit {
		rc.why(pt, in, def)
	}
	return pt
}

func (rc *resultCache) check(pt *part, part, verdict, reason string) {
	c := schema.CacheCheck{
		Schema: schema.CacheLedgerSchema, Time: rc.env.Now().UTC(), Gate: rc.spec.full.Name, Run: rc.run, Step: pt.logical, Part: part,
		Def: rc.pre.defs[pt.logical], Key: pt.key, Verdict: verdict, Reason: reason,
	}
	if pt.hit {
		c.Origin, c.OriginTree, c.Unverified = pt.entry.Run, pt.entry.Tree, !pt.entry.TrustedUnder(rc.spec.keyID())
	}
	if rc.start != nil {
		c.Commit, c.Tree = rc.start.Head, rc.start.Tree
	}
	rc.mu.Lock()
	rc.checks = append(rc.checks, c)
	rc.mu.Unlock()
}

func (r *stepRunner) fromCache(ctx context.Context, step port.Step, inv port.Invocation) (port.Outcome, bool) {
	rc := r.cache
	if rc == nil {
		return port.Outcome{}, false
	}
	pt := rc.decide(ctx, step)
	rc.mu.Lock()
	rc.parts[step.ID] = pt
	rc.mu.Unlock()
	if pt.decision != schema.CacheServed {
		return port.Outcome{}, false
	}
	release := rc.acquire()
	defer release()
	began := rc.spec.prof.begin()
	defer func() { rc.spec.prof.end(step.ID, phaseCacheRead, began) }()
	if err := rc.restore(rc.keyer.original(step.ID), pt); err != nil {
		pt.decision, pt.reason = schema.CacheShadow, "the hit is not used: its output files cannot be restored: "+err.Error()
		return port.Outcome{}, false
	}
	if err := rc.replay(pt, inv.Log); err != nil {
		pt.decision, pt.reason = schema.CacheShadow, "the hit is not used: "+err.Error()
		return port.Outcome{}, false
	}
	pt.served = true
	rc.check(pt, step.ID, schema.CacheServed, "")
	return port.Outcome{Status: schema.StatusPassed, ExitCode: pt.entry.ExitCode}, true
}

func (r *stepRunner) toCache(ctx context.Context, step port.Step, inv port.Invocation, out port.Outcome) {
	rc := r.cache
	if rc == nil {
		return
	}
	rc.mu.Lock()
	pt := rc.parts[step.ID]
	rc.mu.Unlock()
	if pt == nil || pt.key == "" {
		return
	}
	real := r.realOf(out)
	switch {
	case pt.hit && (pt.decision == schema.CacheShadow || pt.decision == schema.CacheProducer):
		verdict, reason, differ := cache.Check(pt.entry, real)
		if verdict == schema.VerdictMiss {
			again := r.rerun(ctx, step)
			second, _, _ := cache.Check(pt.entry, again)
			verdict, reason = cache.Confirm(verdict, reason, second)
		}
		pt.verdict = verdict
		rc.check(pt, step.ID, verdict, reason)
		if verdict == schema.VerdictMiss || (verdict == schema.VerdictUnproven && real.Status == schema.StatusFailed) {
			rc.forget(pt.key)
		}
		if verdict == schema.VerdictMiss {
			rc.printMiss(step.ID, pt, reason, differ)
		}
	case rc.spec.mode.Read && !pt.hit:
		rc.check(pt, step.ID, schema.CacheAbsent, "")
	}
	if out.Status == schema.StatusFailed || out.Status == schema.StatusTimedOut {
		rc.forget(pt.key)
		return
	}
	if out.Status != schema.StatusPassed || pt.noStore != "" || !rc.spec.save {
		return
	}
	tail, _ := fs.Tail(inv.Log, logTail)
	token := r.dir.Name + "/" + step.ID
	release := rc.acquire()
	began := rc.spec.prof.begin()
	files, kept, err := rc.stage(rc.keyer.original(step.ID), pt, inv.Log, token)
	rc.spec.prof.end(step.ID, phaseCacheWrite, began)
	release()
	if err != nil {
		fmt.Fprintf(rc.live, "cache    %s  not stored: %v\n", step.ID, err)
		return
	}
	e := port.CacheEntry{
		Version: port.CacheEntryVersion, Key: pt.key, Step: pt.logical, Part: step.ID, Status: out.Status, ExitCode: out.ExitCode, WallMS: rc.env.Now().Sub(pt.start).Milliseconds(),
		Run: r.dir.Name, RunDir: r.dir.Path, Time: rc.env.Now().UTC(), LogTail: tail, HasLog: kept, Files: files, Restores: kept && len(rc.keyer.original(step.ID).Outputs) > 0,
	}
	if kept {
		rc.mu.Lock()
		rc.staged[step.ID] = token
		rc.mu.Unlock()
	}
	if rc.start != nil {
		e.Commit, e.Tree = rc.start.Head, rc.start.Tree
	}
	rc.mu.Lock()
	rc.puts[step.ID] = e
	rc.mu.Unlock()
}

func (r *stepRunner) realOf(out port.Outcome) cache.Real {
	return cache.Real{Status: out.Status, ExitCode: out.ExitCode}
}

func (r *stepRunner) rerun(ctx context.Context, step port.Step) cache.Real {
	id := step.ID + ".confirm"
	inv := port.Invocation{Step: step, Dir: filepath.Join(r.env.Dir, step.Dir), Log: r.log(id), TmpDir: r.tmpDir(id), Env: r.taskEnv(step.ID)}
	r.note(inv.Log, "the cache entry disagreed with the real run, so the step runs once more to confirm it")
	if step.Isolate == port.IsolateWorktree {
		tree, err := r.addTree(ctx, id)
		if err != nil {
			return cache.Real{Status: schema.StatusCancelled}
		}
		defer func() { _ = r.removeTree(context.WithoutCancel(ctx), tree) }()
		inv.Dir = filepath.Join(tree, step.Dir)
	}
	out := r.executor.Execute(ctx, inv)
	_ = os.RemoveAll(inv.TmpDir)
	return r.realOf(out)
}

func (rc *resultCache) printMiss(id string, pt *part, reason string, differ []string) {
	var b strings.Builder
	fmt.Fprintf(&b, "MISS     %s  the cache entry from run %s (commit %s) said passed: %s; the entry is deleted and the streak reset\n", id, pt.entry.Run, pt.entry.Commit, reason)
	if len(differ) > 0 {
		fmt.Fprintf(&b, "         differs: %s\n", strings.Join(differ, "; "))
	}
	for _, line := range pt.describe {
		fmt.Fprintf(&b, "         key %s\n", line)
	}
	_, _ = io.WriteString(rc.live, b.String())
}

func (rc *resultCache) verified() *fingerprint.Digests {
	rc.seenOne.Do(func() {
		rc.seen = fingerprint.OpenDigests(filepath.Join(rc.env.Dir, stateDir, "cache", "verified"), rc.env.Dir)
	})
	return rc.seen
}

func (rc *resultCache) commit(report *schema.Report, end gitState) error {
	if rc == nil {
		return nil
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	report.Cache = &schema.RunCache{Mode: schema.CacheWrite, Agreements: rc.spec.mode.Agreements}
	switch {
	case rc.spec.mode.Read && !rc.spec.save:
		report.Cache.Mode = schema.CacheRead
	case rc.spec.mode.Read:
		report.Cache.Mode = schema.CacheReadWrite
	}
	now, ok := end.git, end.ok
	switch {
	case rc.start == nil || rc.start.Tree == "" || !ok || now.Tree == "":
		report.Cache.NotStored = "the run has no git tree hash, so nothing proves what it ran on"
	case now.Tree != rc.start.Tree || now.Head != rc.start.Head:
		report.Cache.NotStored = fmt.Sprintf("the tree changed while the run ran (tree %s, then %s): a step wrote a file that is not ignored", short(rc.start.Tree), short(now.Tree))
	}
	checks := rc.checks
	if report.Cache.NotStored != "" {
		checks = slices.DeleteFunc(slices.Clone(checks), func(c schema.CacheCheck) bool { return c.Verdict == schema.VerdictAgree })
	}
	if report.Cache.NotStored == "" && report.Status != schema.StatusCancelled {
		for _, id := range slices.Sorted(maps.Keys(rc.puts)) {
			e := rc.puts[id]
			if err := rc.publish(id, e); err != nil {
				fmt.Fprintf(rc.live, "cache    %s  not stored: %v\n", id, err)
				continue
			}
			report.Cache.Stored++
			if pt := rc.parts[id]; pt != nil {
				pt.stored = true
			}
		}
	}
	rc.dropStaged()
	if rc.seen != nil {
		_ = rc.seen.Save()
	}
	drainRemote(rc.store, rc.live)
	if report.Cache.Stored > 0 {
		rc.evict()
	}
	if report.Cache.NotStored != "" {
		fmt.Fprintf(rc.live, "cache: nothing stored: %s\n", report.Cache.NotStored)
	}
	if len(checks) == 0 {
		return nil
	}
	return rc.env.cacheLedger().Append(checks)
}

func (rc *resultCache) finish(steps []schema.StepRun) {
	if rc == nil {
		return
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	for i := range steps {
		pt := rc.parts[steps[i].ID]
		if pt == nil {
			continue
		}
		sc := &schema.StepCache{Key: pt.key, Decision: pt.decision, Reason: pt.reason, Streak: pt.streak, Verdict: pt.verdict, Stored: pt.stored}
		if pt.hit {
			sc.From, sc.Commit = pt.entry.Run, pt.entry.Commit
		}
		steps[i].Cache = sc
		if pt.served && steps[i].Status == schema.StatusPassed {
			steps[i].Status = schema.StatusCached
			steps[i].Reason = fmt.Sprintf("served from the cache: run %s, commit %s", pt.entry.Run, pt.entry.Commit)
		}
	}
}

func cachedStatus(status schema.Status, steps []schema.StepRun) schema.Status {
	if status != schema.StatusPassed {
		return status
	}
	cached := 0
	for _, s := range steps {
		switch s.Status {
		case schema.StatusCached:
			cached++
		case schema.StatusUnaffected:
		default:
			return status
		}
	}
	if cached == 0 {
		return status
	}
	return schema.StatusCached
}

func runCounts(steps []schema.StepRun) (ran, cached, unaffected int) {
	for _, s := range steps {
		switch s.Status {
		case schema.StatusCached:
			cached++
		case schema.StatusUnaffected:
			unaffected++
		default:
			ran++
		}
	}
	return ran, cached, unaffected
}

func countsText(steps []schema.StepRun) string {
	ran, cached, unaffected := runCounts(steps)
	switch {
	case cached > 0:
		return fmt.Sprintf(" (%d ran, %d cached, %d unaffected)", ran, cached, unaffected)
	case unaffected > 0:
		return fmt.Sprintf(" (%d ran, %d unaffected)", ran, unaffected)
	}
	return ""
}

type cacheObserver struct {
	inner interface {
		Started(s port.Step)
		Finished(r schema.StepRun)
	}
	rc *resultCache
	w  io.Writer
}

func (o cacheObserver) Started(s port.Step) {
	o.inner.Started(s)
}

func (o cacheObserver) Finished(r schema.StepRun) {
	if o.rc != nil {
		o.rc.mu.Lock()
		pt := o.rc.parts[r.ID]
		o.rc.mu.Unlock()
		if pt != nil && pt.served && r.Status == schema.StatusPassed {
			fmt.Fprintf(o.w, "cached   %s  from run %s, commit %s\n", r.ID, pt.entry.Run, pt.entry.Commit)
			return
		}
	}
	o.inner.Finished(r)
}

func planCache(ctx context.Context, env Env, spec *cacheSpec, run port.Gate, writeOnly bool, warn io.Writer) (*schema.CachePlan, error) {
	store, err := env.specStore(ctx, spec)
	if err != nil {
		return nil, err
	}
	k := &keyer{env: env, spec: spec, tools: map[string]cache.Tool{}, lists: map[string]golist.Closure{}}
	if git, ok := env.Registry.Repo.Head(ctx, env.Dir); ok {
		k.dirty, spec.mode.Tree = git.Dirty, git.Tree
	}
	pre, err := prepare(ctx, k, store, run, writeOnly, warn)
	drainRemote(store, warn)
	if err != nil {
		return nil, err
	}
	mode := schema.CacheWrite
	switch {
	case spec.mode.Read && !spec.save:
		mode = schema.CacheRead
	case spec.mode.Read:
		mode = schema.CacheReadWrite
	}
	return &schema.CachePlan{Mode: mode, Agreements: spec.mode.Agreements, Steps: pre.order}, nil
}

func (rc *resultCache) forget(key string) {
	if rc.spec.save {
		_, _ = rc.store.Delete(key)
	}
}

func (rc *resultCache) evict() {
	cfg := rc.spec.cfg
	if cfg.MaxAge <= 0 && cfg.MaxSize <= 0 {
		return
	}
	items, err := rc.store.List()
	if err != nil {
		fmt.Fprintf(rc.live, "cache: cannot evict: %v\n", err)
		return
	}
	keep := map[string]bool{}
	for _, e := range rc.puts {
		keep[e.Key] = true
	}
	var gone int
	for _, key := range cache.Evict(items, rc.env.Now(), cfg.MaxAge, cfg.MaxSize, keep) {
		if ok, _ := rc.store.Delete(key); ok {
			gone++
		}
	}
	if gone > 0 {
		fmt.Fprintf(rc.live, "cache: evicted %s over the limits\n", plural(gone, "entry"))
	}
}

func slotsOf(n int) chan struct{} {
	if n < 1 {
		return nil
	}
	return make(chan struct{}, n)
}

func (rc *resultCache) acquire() func() {
	if rc.slots == nil {
		return func() {}
	}
	rc.slots <- struct{}{}
	return func() { <-rc.slots }
}
