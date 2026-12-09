package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/versatile-sh/shinsoku/core/affect"
	"github.com/versatile-sh/shinsoku/core/filter"
	"github.com/versatile-sh/shinsoku/core/plan"
	"github.com/versatile-sh/shinsoku/lockfile"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/workspace"
)

const (
	watchByPackage = "package"
	watchByInputs  = "inputs"
	maxHashed      = 64 << 20
	maxHashedPaths = 256
)

type watchUnit struct {
	tasks   []string
	closure map[string]bool
}

type watchSelector struct {
	env      Env
	g        port.Gate
	by       string
	always   affect.Patterns
	inputs   map[string]affect.Patterns
	outputs  map[string]affect.Patterns
	needers  map[string][]string
	goSteps  []port.Step
	w        port.Workspace
	packages map[string][]string
	byID     map[string]port.Step
	mu       sync.Mutex
	locks    map[string]string
	lockErr  error
}

func newWatchSelector(env Env, g port.Gate, by string) (*watchSelector, error) {
	s := &watchSelector{env: env, g: g, by: by, inputs: map[string]affect.Patterns{}, needers: map[string][]string{}, outputs: map[string]affect.Patterns{}, packages: map[string][]string{}, byID: map[string]port.Step{}}
	var err error
	if s.always, err = affect.Compile(append(slices.Clone(affect.DefaultAlways), g.Always...)); err != nil {
		return nil, err
	}
	for _, step := range g.Steps {
		s.byID[step.ID] = step
		globs, err := plan.AffectInputs(step)
		if err != nil {
			return nil, err
		}
		if s.inputs[step.ID], err = affect.Compile(globs); err != nil {
			return nil, err
		}
		if len(step.Outputs) > 0 {
			out, err := affect.Compile(step.Outputs)
			if err != nil {
				return nil, err
			}
			s.outputs[step.ID] = out
		}
		for _, n := range slices.Concat(step.Needs, step.With) {
			s.needers[n] = append(s.needers[n], step.ID)
		}
		if step.Go != nil {
			s.goSteps = append(s.goSteps, step)
		}
		if step.Package != "" {
			s.packages[step.Package] = append(s.packages[step.Package], step.ID)
		}
	}
	if len(s.packages) == 0 {
		return s, nil
	}
	w, ok, err := env.Registry.Workspace.Workspace(env.Dir)
	if err != nil {
		return nil, err
	}
	if ok {
		s.w = w
		s.locks, s.lockErr = lockfile.Closures(env.Dir, w.Manager, w)
	}
	return s, nil
}

func (s *watchSelector) graphFile(p string) bool {
	if len(s.w.Packages) == 0 {
		return false
	}
	switch path.Base(p) {
	case rootManifest, "turbo.json", "turbo.jsonc":
		return true
	}
	return p == "pnpm-workspace.yaml" || s.rootTurboFile(p)
}

func (s *watchSelector) rootTurboFile(p string) bool {
	name, _ := s.env.lookup("TURBO_ROOT_TURBO_JSON")
	if name == "" {
		return false
	}
	rel, err := filepath.Rel(s.env.Dir, s.env.file(name))
	return err == nil && filepath.ToSlash(rel) == p
}

func (s *watchSelector) reads(u watchUnit, p string) bool {
	if ok, _ := s.always.Match(p); ok || slices.Contains(lockfile.Files, p) {
		return true
	}
	var owners []string
	if s.by == watchByPackage && len(s.w.Packages) > 0 {
		owners, _ = filter.Owners(s.w, nil, []string{p})
	}
	for id := range u.closure {
		step := s.byID[id]
		if step.Go != nil {
			return true
		}
		if ok, _ := s.inputs[id].Match(p); ok {
			return true
		}
		if step.Package != "" && slices.ContainsFunc(owners, func(o string) bool {
			return o == step.Package || slices.Contains(workspace.Closure(s.w, step.Package), o)
		}) {
			return true
		}
	}
	return false
}

func (s *watchSelector) output(p string) bool {
	for _, o := range s.outputs {
		if ok, _ := o.Match(p); ok {
			return true
		}
	}
	return false
}

func (s *watchSelector) pick(ctx context.Context, units map[string]watchUnit, paths []string) map[string][]string {
	hit, all := s.hit(ctx, paths)
	out := map[string][]string{}
	if all {
		for name := range units {
			out[name] = nil
		}
		return out
	}
	for id := range hit {
		s.descend(id, hit)
	}
	for name, u := range units {
		var steps []string
		for id := range hit {
			if u.closure[id] {
				steps = append(steps, id)
			}
		}
		if len(steps) > 0 {
			out[name] = slices.Sorted(slices.Values(steps))
		}
	}
	return out
}

func (s *watchSelector) descend(id string, hit map[string]bool) {
	for _, n := range s.needers[id] {
		if !hit[n] {
			hit[n] = true
			s.descend(n, hit)
		}
	}
}

func (s *watchSelector) hit(ctx context.Context, paths []string) (map[string]bool, bool) {
	hit := map[string]bool{}
	for _, p := range paths {
		if ok, _ := s.always.Match(p); ok {
			return nil, true
		}
	}
	changed, all := s.lockChanges(paths)
	if all {
		return nil, true
	}
	if s.by == watchByPackage && len(s.w.Packages) > 0 {
		owners, err := filter.Owners(s.w, nil, paths)
		if err != nil {
			return nil, true
		}
		changed = append(changed, owners...)
		for _, n := range slices.Clone(changed) {
			changed = append(changed, workspace.Dependents(s.w, n)...)
		}
	}
	for _, n := range changed {
		for _, id := range s.packages[n] {
			hit[id] = true
		}
	}
	var goSteps []port.Step
	for _, step := range s.g.Steps {
		if hit[step.ID] {
			continue
		}
		in := s.inputs[step.ID]
		if slices.ContainsFunc(paths, func(p string) bool { ok, _ := in.Match(p); return ok }) {
			hit[step.ID] = true
			continue
		}
		if step.Go != nil {
			goSteps = append(goSteps, step)
		}
	}
	if len(goSteps) > 0 {
		files, err := goClosureFiles(ctx, s.env, goSteps)
		if err != nil {
			return nil, true
		}
		for _, step := range goSteps {
			if slices.ContainsFunc(paths, func(p string) bool { return files[step.ID][p] }) {
				hit[step.ID] = true
			}
		}
	}
	return hit, false
}

func (s *watchSelector) lockChanges(paths []string) ([]string, bool) {
	if len(s.w.Packages) == 0 || !slices.ContainsFunc(paths, func(p string) bool { return slices.Contains(lockfile.Files, p) }) {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	before, beforeErr := s.locks, s.lockErr
	after, err := lockfile.Closures(s.env.Dir, s.w.Manager, s.w)
	s.locks, s.lockErr = after, err
	if err != nil || beforeErr != nil {
		return nil, true
	}
	var out []string
	for _, p := range s.w.Packages {
		was, okBefore := before[p.Name]
		is, okAfter := after[p.Name]
		if okBefore != okAfter || was != is {
			out = append(out, p.Name)
		}
	}
	return out, false
}

func watchUnits(g port.Gate, tasks []string, closures map[string][]string) map[string]watchUnit {
	parent := map[string]string{}
	var find func(t string) string
	find = func(t string) string {
		if p, ok := parent[t]; ok && p != t {
			parent[t] = find(p)
			return parent[t]
		}
		return t
	}
	owner := map[string]string{}
	sorted := slices.Sorted(slices.Values(tasks))
	for _, t := range sorted {
		if !restartable(g, closures[t]) {
			continue
		}
		for _, id := range closures[t] {
			o, ok := owner[id]
			if !ok {
				owner[id] = t
				continue
			}
			if a, b := find(o), find(t); a != b {
				parent[max(a, b)] = min(a, b)
			}
		}
	}
	members := map[string][]string{}
	for _, t := range sorted {
		r := find(t)
		members[r] = append(members[r], t)
	}
	out := map[string]watchUnit{}
	for _, m := range members {
		u := watchUnit{tasks: m, closure: map[string]bool{}}
		for _, t := range m {
			for _, id := range closures[t] {
				u.closure[id] = true
			}
		}
		out[strings.Join(m, " ")] = u
	}
	return out
}

type stepHolder struct {
	unit    string
	lasting bool
}

type stepLocks struct {
	mu      sync.Mutex
	held    map[string]stepHolder
	changed chan struct{}
}

func newStepLocks() *stepLocks {
	return &stepLocks{held: map[string]stepHolder{}, changed: make(chan struct{})}
}

func (l *stepLocks) acquire(ctx context.Context, unit string, ids []string, lasting bool) (func(), error) {
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	for {
		l.mu.Lock()
		free := true
		for _, id := range ids {
			h, busy := l.held[id]
			if busy && h.lasting {
				l.mu.Unlock()
				return nil, fmt.Errorf("watch: %s needs step %s, which the persistent run of %s holds until watch stops", unit, id, h.unit)
			}
			free = free && !busy
		}
		if free {
			for _, id := range ids {
				l.held[id] = stepHolder{unit: unit, lasting: lasting}
			}
			l.mu.Unlock()
			return func() { l.release(ids) }, nil
		}
		wait := l.changed
		l.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (l *stepLocks) release(ids []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, id := range ids {
		delete(l.held, id)
	}
	close(l.changed)
	l.changed = make(chan struct{})
}

func (l *stepLocks) run(ctx context.Context, g port.Gate, unit string, steps []string, run func(args []string) error) error {
	if steps == nil {
		for _, t := range strings.Fields(unit) {
			steps = append(steps, plan.Named(g, t)...)
		}
	}
	if len(steps) == 0 {
		return fmt.Errorf("watch: %s has no step in the configuration now loaded; the next change reruns it", unit)
	}
	sub, err := plan.Select(g, steps)
	if err != nil {
		return err
	}
	lasting := map[string]bool{}
	for _, s := range sub.Steps {
		if s.Persistent {
			lasting[s.ID] = true
			for _, w := range s.With {
				lasting[w] = true
			}
		}
	}
	var first, last []string
	for _, s := range sub.Steps {
		if lasting[s.ID] {
			last = append(last, s.ID)
		} else {
			first = append(first, s.ID)
		}
	}
	if len(first) > 0 {
		release, err := l.acquire(ctx, unit, first, false)
		if err != nil {
			return err
		}
		if len(last) == 0 {
			defer release()
			return run(steps)
		}
		err = run(append([]string{"--only"}, first...))
		release()
		if err != nil {
			return err
		}
	}
	release, err := l.acquire(ctx, unit, last, true)
	if err != nil {
		return err
	}
	defer release()
	return run(append([]string{"--only"}, last...))
}

type contentHashes struct {
	root string
	mu   sync.Mutex
	seen map[string][sha256.Size]byte
}

func newContentHashes(root string) *contentHashes {
	return &contentHashes{root: root, seen: map[string][sha256.Size]byte{}}
}

func (c *contentHashes) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.seen)
}

func (c *contentHashes) unchanged(paths []string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(paths) > maxHashedPaths {
		for _, p := range paths {
			delete(c.seen, p)
		}
		return nil
	}
	var out []string
	for _, p := range paths {
		sum, ok := c.hash(p)
		if !ok {
			delete(c.seen, p)
			continue
		}
		if old, seen := c.seen[p]; seen && old == sum {
			out = append(out, p)
		}
		c.seen[p] = sum
	}
	return out
}

func (c *contentHashes) hash(p string) ([sha256.Size]byte, bool) {
	name := filepath.Join(c.root, filepath.FromSlash(p))
	info, err := os.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return sha256.Sum256([]byte("gone")), true
	case err != nil:
		return [sha256.Size]byte{}, false
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(name)
		return sha256.Sum256([]byte("link\x00" + target)), err == nil
	case !info.Mode().IsRegular() || info.Size() > maxHashed:
		return [sha256.Size]byte{}, false
	}
	f, err := os.OpenInRoot(c.root, filepath.FromSlash(p))
	if err != nil {
		return [sha256.Size]byte{}, false
	}
	defer f.Close()
	h := sha256.New()
	_, _ = io.WriteString(h, info.Mode().Perm().String())
	if _, err := io.Copy(h, f); err != nil {
		return [sha256.Size]byte{}, false
	}
	var sum [sha256.Size]byte
	copy(sum[:], h.Sum(nil))
	return sum, true
}
