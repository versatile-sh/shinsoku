// Package fingerprint reads what a step's result can depend on from the disk: the files its globs match, the files that
// build the Go packages it tests, the variables it inherits and its definition, as the digests a cache key is made of.
package fingerprint

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/versatile-sh/shinsoku/core/affect"
	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/gitrepo"
	"github.com/versatile-sh/shinsoku/golist"
	"github.com/versatile-sh/shinsoku/port"
)

// ErrUnhashable wraps every reason a step's inputs cannot be hashed: an unreadable file, a path outside the project, a file
// an isolated step would not see.
var ErrUnhashable = errors.New("cannot be hashed")

// ModuleFiles are the files of a Go module or workspace that can change every package.
var ModuleFiles = []string{"go.mod", "go.sum", "go.work", "go.work.sum"}

// Tree is the project root, for an isolated step the HEAD files it sees keyed by HEAD mode and object id (nil: all), and
// a Memo that keeps a folder walked or a file digested for one step from being read again for the next.
type Tree struct {
	Root    string
	Tracked map[string]string
	Memo    *Memo
}

func (t Tree) head(rel string) (cache.File, bool) {
	id := t.Tracked[rel]
	if !strings.HasPrefix(id, "100644 ") && !strings.HasPrefix(id, "100755 ") {
		return cache.File{}, false
	}
	return cache.File{Path: rel, Digest: cache.Digest([]byte("head:" + id))}, true
}

// Memo remembers the file lists, files and digests one run has already read, with no new stat, and every path they came from;
// it is valid for one run only, and takes from disk, then gives back to it, the digests of files whose stat is unchanged.
type Memo struct {
	mu      sync.Mutex
	start   time.Time
	disk    *Digests
	hashed  int
	walks   map[string][]string
	digests map[string]string
	read    map[string]bool
	absent  map[string]bool
	lists   map[string]map[string]iofs.FileMode
	folders map[string]iofs.FileInfo
	reals   map[string]string
	files   map[fileKey]cache.File
	kinds   map[string]kind
	statted int
}

type fileKey struct {
	root, rel string
	isolated  bool
}

// NewMemo returns an empty Memo whose reads all start at start, backed by the digests of earlier runs in disk (nil for none).
func NewMemo(start time.Time, disk *Digests) *Memo {
	return &Memo{start: start, disk: disk, walks: map[string][]string{}, digests: map[string]string{}, read: map[string]bool{}, absent: map[string]bool{}, lists: map[string]map[string]iofs.FileMode{}, folders: map[string]iofs.FileInfo{}, reals: map[string]string{}, files: map[fileKey]cache.File{}, kinds: map[string]kind{}}
}

type kind uint8

const (
	kindAbsent kind = iota
	kindDir
	kindFile
)

func (m *Memo) kindOf(abs string) (kind, error) {
	if m != nil {
		m.mu.Lock()
		k, ok := m.kinds[abs]
		m.mu.Unlock()
		if ok {
			return k, nil
		}
	}
	info, err := os.Lstat(abs)
	k := kindFile
	switch {
	case errors.Is(err, iofs.ErrNotExist):
		k = kindAbsent
	case err != nil:
		return kindAbsent, err
	case info.IsDir():
		k = kindDir
	}
	if m != nil {
		m.mu.Lock()
		m.kinds[abs] = k
		m.statted++
		m.mu.Unlock()
	}
	return k, nil
}

// Statted is how many paths kindOf has read from disk, each once.
func (m *Memo) Statted() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statted
}

func (m *Memo) note(abs string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.read[abs] = true
	m.mu.Unlock()
}

func (m *Memo) noteAbsent(abs string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.absent[abs] = true
	m.mu.Unlock()
}

func (m *Memo) noteEntry(parent, abs string, d iofs.DirEntry, walked bool) {
	if m == nil {
		return
	}
	var info iofs.FileInfo
	if walked {
		info, _ = d.Info()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if parent != "" {
		if m.lists[parent] == nil {
			m.lists[parent] = map[string]iofs.FileMode{}
		}
		m.lists[parent][d.Name()] = d.Type()
	}
	if walked {
		m.read[abs] = true
		if m.lists[abs] == nil {
			m.lists[abs] = map[string]iofs.FileMode{}
		}
		if info != nil {
			m.folders[abs] = pinIdentity(info)
		}
	}
}

// Unchanged reports whether nothing the memo read has changed since it was made: change times older than the 2 second
// racy margin, or a walked folder that still lists the same entries; an absent path must still be absent.
func (m *Memo) Unchanged() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for p := range m.absent {
		if _, err := os.Lstat(p); !errors.Is(err, iofs.ErrNotExist) {
			return false
		}
	}
	limit := m.start.Add(-racyMargin)
	for p := range m.read {
		info, err := os.Lstat(p)
		for range 2 {
			if err != nil {
				return false
			}
			changed, ok := changeTime(p, info)
			if (!ok || !changed.Before(limit)) && !m.sameEntries(p, info) {
				return false
			}
			if info.Mode()&iofs.ModeSymlink == 0 {
				break
			}
			info, err = os.Stat(p)
		}
	}
	return true
}

const racyMargin = 2 * time.Second

func pinIdentity(info iofs.FileInfo) iofs.FileInfo {
	os.SameFile(info, info)
	return info
}

func (m *Memo) sameEntries(dir string, info iofs.FileInfo) bool {
	want, listed := m.lists[dir]
	walked, seen := m.folders[dir]
	if !listed || !seen || !info.IsDir() || !os.SameFile(walked, info) {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(want) {
		return false
	}
	for _, e := range entries {
		if typ, ok := want[e.Name()]; !ok || typ != e.Type() {
			return false
		}
	}
	return true
}

func (m *Memo) real(p string) string {
	if m != nil {
		m.mu.Lock()
		r, ok := m.reals[p]
		m.mu.Unlock()
		if ok {
			return r
		}
	}
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		r = p
	}
	if m != nil {
		m.mu.Lock()
		m.reals[p] = r
		m.mu.Unlock()
	}
	return r
}

func (m *Memo) walked(start string) ([]string, bool) {
	if m == nil {
		return nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.walks[start]
	return l, ok
}

func (m *Memo) keepWalk(start string, l []string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.walks[start] = l
	m.mu.Unlock()
}

func (m *Memo) digest(abs, prefix string, info iofs.FileInfo) (string, error) {
	key := prefix + "\x00" + abs
	m.note(abs)
	if m != nil {
		m.mu.Lock()
		d, ok := m.digests[key]
		m.mu.Unlock()
		if ok {
			return d, nil
		}
	}
	at, stamped := m.stamp(abs, info)
	if stamped {
		if d, ok := m.disk.lookup(key, at); ok {
			m.remember(key, d, false)
			return d, nil
		}
	}
	d, err := digestFile(abs, prefix)
	if err != nil {
		return "", err
	}
	if stamped {
		m.disk.keep(key, at, d, m.start)
	}
	m.remember(key, d, true)
	return d, nil
}

func (m *Memo) stamp(abs string, info iofs.FileInfo) (stamp, bool) {
	if m == nil || m.disk == nil {
		return stamp{}, false
	}
	if info == nil || !info.Mode().IsRegular() {
		var err error
		if info, err = os.Stat(abs); err != nil {
			return stamp{}, false
		}
	}
	return stampOf(abs, info)
}

func (m *Memo) remember(key, digest string, hashed bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.digests[key] = digest
	if hashed {
		m.hashed++
	}
	m.mu.Unlock()
}

// Files returns the files under the root that globs select (only tracked ones when Tracked is set), with their digests, by path.
// A glob that reaches outside the root, a symlink that leaves it and an unreadable file are errors wrapping ErrUnhashable.
func (t Tree) Files(globs []string) ([]cache.File, error) {
	if len(globs) == 0 {
		return nil, nil
	}
	p, err := affect.Compile(globs)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnhashable, err)
	}
	var roots []string
	for _, g := range globs {
		body := strings.TrimPrefix(strings.TrimSpace(g), "./")
		if strings.HasPrefix(body, "!") {
			continue
		}
		segs := strings.Split(strings.TrimSuffix(body, "/"), "/")
		if slices.Contains(segs, "..") {
			return nil, fmt.Errorf("%w: the pattern %q reaches outside the project", ErrUnhashable, g)
		}
		i := slices.IndexFunc(segs, func(s string) bool { return strings.ContainsAny(s, "*?[") })
		if i < 0 {
			i = len(segs)
		}
		roots = append(roots, path.Join(segs[:i]...))
	}
	seen := map[string]bool{}
	var out []cache.File
	for _, r := range roots {
		err := t.walk(r, func(rel string) error {
			if seen[rel] {
				return nil
			}
			seen[rel] = true
			if ok, _ := p.Match(rel); !ok || (t.Tracked != nil && t.Tracked[rel] == "") {
				return nil
			}
			f, err := t.file(rel)
			if err != nil {
				return err
			}
			out = append(out, f)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	slices.SortFunc(out, func(a, b cache.File) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

// Paths returns the digests of rels that exist as files under the root, in path order, skipping one that is not on disk.
// A symlink that leaves the root and an unreadable file are errors wrapping ErrUnhashable; Tracked limits an isolated step.
func (t Tree) Paths(rels []string) ([]cache.File, error) {
	seen := map[string]bool{}
	var out []cache.File
	for _, rel := range rels {
		rel = path.Clean(rel)
		if rel == "." || rel == "" || rel == ".." || strings.HasPrefix(rel, "../") || seen[rel] {
			continue
		}
		seen[rel] = true
		if t.Tracked != nil && t.Tracked[rel] == "" {
			continue
		}
		abs := filepath.Join(t.Root, filepath.FromSlash(rel))
		k, err := t.Memo.kindOf(abs)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnhashable, err)
		}
		if k != kindFile {
			continue
		}
		f, err := t.file(rel)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b cache.File) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

func (t Tree) walk(rel string, visit func(rel string) error) error {
	start := filepath.Join(t.Root, filepath.FromSlash(rel))
	if files, ok := t.Memo.walked(start); ok {
		for _, r := range files {
			if err := visit(r); err != nil {
				return err
			}
		}
		return nil
	}
	if _, err := os.Lstat(start); errors.Is(err, iofs.ErrNotExist) {
		t.Memo.noteAbsent(start)
		t.Memo.keepWalk(start, []string{})
		return nil
	}
	var files []string
	err := filepath.WalkDir(start, func(p string, d iofs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("%w: %w", ErrUnhashable, err)
		}
		r, err := filepath.Rel(t.Root, p)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrUnhashable, err)
		}
		r = filepath.ToSlash(r)
		parent := ""
		if p != start {
			parent = filepath.Dir(p)
		}
		if d.IsDir() {
			if d.Name() == ".git" || r == ".shinsoku" || r == ".vtc" {
				t.Memo.noteEntry(parent, p, d, false)
				return filepath.SkipDir
			}
			t.Memo.noteEntry(parent, p, d, true)
			return nil
		}
		t.Memo.noteEntry(parent, p, d, false)
		files = append(files, r)
		return nil
	})
	if err != nil {
		return err
	}
	t.Memo.keepWalk(start, files)
	for _, r := range files {
		if err := visit(r); err != nil {
			return err
		}
	}
	return nil
}

func (t Tree) file(rel string) (cache.File, error) {
	key := fileKey{t.Root, rel, t.Tracked != nil}
	if m := t.Memo; m != nil {
		m.mu.Lock()
		f, ok := m.files[key]
		m.mu.Unlock()
		if ok {
			return f, nil
		}
	}
	f, err := t.readFile(rel)
	if err == nil && t.Memo != nil {
		t.Memo.mu.Lock()
		t.Memo.files[key] = f
		t.Memo.mu.Unlock()
	}
	return f, err
}

func (t Tree) readFile(rel string) (cache.File, error) {
	abs := filepath.Join(t.Root, filepath.FromSlash(rel))
	t.Memo.note(abs)
	info, err := os.Lstat(abs)
	if err != nil {
		return cache.File{}, fmt.Errorf("%w: %w", ErrUnhashable, err)
	}
	if f, ok := t.head(rel); ok {
		return f, nil
	}
	headLink := strings.HasPrefix(t.Tracked[rel], "120000 ")
	if headLink && info.Mode()&iofs.ModeSymlink == 0 {
		return cache.File{}, fmt.Errorf("%w: %s is a symlink in HEAD but not on disk, so the isolated worktree would not run what is here", ErrUnhashable, rel)
	}
	prefix := ""
	if info.Mode()&iofs.ModeSymlink != 0 {
		link, err := os.Readlink(abs)
		if err != nil {
			return cache.File{}, fmt.Errorf("%w: %w", ErrUnhashable, err)
		}
		link = filepath.ToSlash(link)
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return cache.File{}, fmt.Errorf("%w: %w", ErrUnhashable, err)
		}
		if !t.inside(real) {
			return cache.File{}, fmt.Errorf("%w: %s links outside the project, to %s", ErrUnhashable, rel, link)
		}
		if headLink && !sameLink(t.Tracked[rel], link) {
			return cache.File{}, fmt.Errorf("%w: %s links to %s, which is not its link in HEAD, so the isolated worktree would not run it", ErrUnhashable, rel, link)
		}
		if st, err := os.Stat(real); err == nil && st.IsDir() {
			return cache.File{Path: rel, Digest: cache.Digest([]byte("symlink:" + link))}, nil
		}
		if t.Tracked != nil {
			target := t.name(real)
			id := t.Tracked[target]
			if id == "" {
				return cache.File{}, fmt.Errorf("%w: %s links to %s, which is not in HEAD, so the isolated worktree would not have it", ErrUnhashable, rel, target)
			}
			return cache.File{Path: rel, Digest: cache.Digest([]byte("symlink:" + link + "\n" + id))}, nil
		}
		prefix = "symlink:" + link + "\n"
	}
	d, err := t.Memo.digest(abs, prefix, info)
	if err != nil {
		return cache.File{}, err
	}
	return cache.File{Path: rel, Digest: d}, nil
}

func sameLink(meta, link string) bool {
	fields := strings.Fields(meta)
	if len(fields) != 3 {
		return false
	}
	id, ok := gitrepo.LinkObject(link, len(fields[2]))
	return ok && id == fields[2]
}

func (t Tree) inside(p string) bool {
	return within(t.Memo.real(t.Root), p) || within(t.Root, p)
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func digestFile(abs, prefix string) (string, error) {
	f, err := os.Open(abs)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrUnhashable, err)
	}
	defer f.Close()
	h := sha256.New()
	_, _ = io.WriteString(h, prefix)
	buf := takeBuffer()
	defer giveBuffer(buf)
	for {
		n, err := f.Read(*buf)
		_, _ = h.Write((*buf)[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("%w: read %s: %w", ErrUnhashable, abs, err)
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

var spare = make(chan *[]byte, 8)

func takeBuffer() *[]byte {
	select {
	case b := <-spare:
		return b
	default:
		b := make([]byte, 32<<10)
		return &b
	}
}

func giveBuffer(b *[]byte) {
	select {
	case spare <- b:
	default:
	}
}

// Go returns the files that build pkgs and their tests, every testdata folder of theirs, and the module files from dir up to
// the root; a package of a module at a version is named path@version instead, since go.sum pins its content.
func (t Tree) Go(dir string, pkgs []golist.Package) ([]cache.File, []string, error) {
	var files []cache.File
	var modules []string
	seen := map[string]bool{}
	add := func(abs string) error {
		rel := t.name(abs)
		if seen[rel] {
			return nil
		}
		seen[rel] = true
		if t.Tracked != nil {
			f, ok := t.head(rel)
			if !ok {
				return fmt.Errorf("%w: %s is not in HEAD, so the isolated worktree would not have it", ErrUnhashable, rel)
			}
			files = append(files, f)
			return nil
		}
		d, err := t.Memo.digest(abs, "", nil)
		if err != nil {
			return err
		}
		files = append(files, cache.File{Path: rel, Digest: d})
		return nil
	}
	for _, p := range pkgs {
		if p.Standard || golist.GeneratedTestMain(p) {
			continue
		}
		if m := versioned(p.Module); m != "" {
			if !slices.Contains(modules, m) {
				modules = append(modules, m)
			}
			continue
		}
		if p.Dir == "" {
			return nil, nil, fmt.Errorf("%w: package %s has no folder", ErrUnhashable, p.ImportPath)
		}
		t.Memo.note(p.Dir)
		for _, f := range append(p.BuildFiles(), p.TestFiles()...) {
			if !filepath.IsAbs(f) {
				f = filepath.Join(p.Dir, f)
			}
			if err := add(f); err != nil {
				return nil, nil, err
			}
		}
		if p.Module != nil && p.Module.GoMod != "" {
			if err := add(p.Module.GoMod); err != nil && !errors.Is(err, iofs.ErrNotExist) {
				return nil, nil, err
			}
		}
		testdata := filepath.Join(p.Dir, "testdata")
		if st, err := os.Stat(testdata); err == nil && st.IsDir() {
			err := filepath.WalkDir(testdata, func(q string, d iofs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() {
					t.Memo.note(q)
					return nil
				}
				return add(q)
			})
			if err != nil {
				return nil, nil, fmt.Errorf("%w: %w", ErrUnhashable, err)
			}
		}
	}
	for d := filepath.Join(t.Root, filepath.FromSlash(dir)); ; d = filepath.Dir(d) {
		t.Memo.note(d)
		for _, name := range ModuleFiles {
			if _, err := os.Stat(filepath.Join(d, name)); err == nil {
				if err := add(filepath.Join(d, name)); err != nil {
					return nil, nil, err
				}
			}
		}
		if !(within(t.Root, d) || t.inside(t.Memo.real(d))) || d == filepath.Clean(t.Root) || d == filepath.Dir(d) {
			break
		}
	}
	slices.SortFunc(files, func(a, b cache.File) int { return strings.Compare(a.Path, b.Path) })
	slices.Sort(modules)
	return files, modules, nil
}

func (t Tree) name(abs string) string {
	realRoot := t.Memo.real(t.Root)
	real := abs
	if info, err := os.Lstat(abs); err == nil && info.Mode()&iofs.ModeSymlink != 0 {
		real = t.Memo.real(abs)
	} else if err == nil {
		real = filepath.Join(t.Memo.real(filepath.Dir(abs)), filepath.Base(abs))
	}
	for _, root := range []string{realRoot, t.Root} {
		for _, p := range []string{real, abs} {
			if rel, err := filepath.Rel(root, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return filepath.ToSlash(rel)
			}
		}
	}
	return abs
}

func versioned(m *golist.Module) string {
	switch {
	case m == nil || m.Main:
		return ""
	case m.Replace != nil && m.Replace.Version != "":
		return m.Path + "=>" + m.Replace.Path + "@" + m.Replace.Version
	case m.Replace != nil:
		return ""
	case m.Version != "":
		return m.Path + "@" + m.Version
	}
	return ""
}

// Volatile are the inherited variables left out of every key: terminal, session, shell, ssh and gpg agents, TURBO_HASH, TURBO_IS_TUI,
// the run options, and the remote cache and affected settings, so a new token, key or address keeps the cache.
var Volatile = []string{
	"_", "PWD", "OLDPWD", "SHLVL", "TERM", "TERM_*", "COLORTERM", "COLUMNS", "LINES", "WINDOWID", "DISPLAY", "WAYLAND_DISPLAY",
	"SSH_AUTH_SOCK", "SSH_AGENT_PID", "SSH_CLIENT", "SSH_CONNECTION", "SSH_TTY", "GPG_AGENT_INFO", "GPG_TTY",
	"DBUS_SESSION_BUS_ADDRESS", "XDG_SESSION_*", "XDG_VTNR", "XDG_SEAT", "TMUX", "TMUX_PANE", "STY", "LS_COLORS", "LSCOLORS",
	"HISTFILE", "HISTSIZE", "HISTFILESIZE", "HISTCONTROL", "PS1", "PS2", "PS4", "PROMPT_COMMAND", "MAIL", "VTE_VERSION",
	"KITTY_*", "ALACRITTY_*", "ITERM_*", "WEZTERM_*", "KONSOLE_*", "GNOME_TERMINAL_*", "TERMINAL_EMULATOR",
	"TURBO_HASH", "TURBO_IS_TUI", "TURBO_FORCE", "TURBO_CACHE", "TURBO_CACHE_DIR", "TURBO_CACHE_MAX_AGE", "TURBO_CACHE_MAX_SIZE",
	"TURBO_ENV_MODE", "TURBO_CONCURRENCY", "TURBO_UI", "TURBO_RUN_SUMMARY", "TURBO_REMOTE_ONLY", "TURBO_REMOTE_CACHE_READ_ONLY",
	"TURBO_REMOTE_CACHE_TIMEOUT", "TURBO_REMOTE_CACHE_UPLOAD_TIMEOUT", "TURBO_PREFLIGHT", "TURBO_TEAMID", "TURBO_ROOT_TURBO_JSON",
	"TURBO_LOG_FILE", "TURBO_LOG_ORDER", "TURBO_PRINT_VERSION_DISABLED", "TURBO_NO_UPDATE_NOTIFIER", "TURBO_DANGEROUSLY_DISABLE_PACKAGE_MANAGER_CHECK",
	"TURBO_API", "SHINSOKU_API", "TURBO_TOKEN", "SHINSOKU_TOKEN", "TURBO_TEAM", "SHINSOKU_TEAM", "TURBO_REMOTE_CACHE_SIGNATURE_KEY",
	"SHINSOKU_REMOTE_CACHE_SIGNATURE_KEY", "TURBO_SCM_BASE", "TURBO_SCM_HEAD", "SHINSOKU_SCM_BASE", "SHINSOKU_SCM_HEAD",
}

// Inherited returns the variables of environ that are not in env (the step sets those), Volatile or ignore, as KEY=VALUE.
// The values only ever reach a hash.
func Inherited(environ []string, env map[string]string, ignore []string) []string {
	return Unset(Kept(environ, ignore), env)
}

// Kept returns the variables of environ that Volatile and ignore do not name, sorted, for Unset to narrow per step.
func Kept(environ []string, ignore []string) []string {
	patterns := slices.Concat(Volatile, ignore)
	var out []string
	for _, kv := range environ {
		name, _, ok := strings.Cut(kv, "=")
		if !ok || name == "" {
			continue
		}
		if slices.ContainsFunc(patterns, func(p string) bool {
			m, err := path.Match(p, name)
			return err == nil && m
		}) {
			continue
		}
		out = append(out, kv)
	}
	slices.Sort(out)
	return out
}

// Unset returns the variables of kept that env does not set, in order.
func Unset(kept []string, env map[string]string) []string {
	var out []string
	for _, kv := range kept {
		name, _, _ := strings.Cut(kv, "=")
		if _, set := env[name]; !set {
			out = append(out, kv)
		}
	}
	return out
}

type definition struct {
	ID       string            `json:"id"`
	Run      []string          `json:"run"`
	Dir      string            `json:"dir"`
	Env      map[string]string `json:"env"`
	Declared []string          `json:"declared,omitempty"`
	Relayed  []string          `json:"relayed,omitempty"`
	Strict   bool              `json:"strict,omitempty"`
	Needs    []string          `json:"needs"`
	Locks    []string          `json:"locks"`
	Timeout  int64             `json:"timeout_ns"`
	Isolate  string            `json:"isolate"`
	Inputs   []string          `json:"inputs"`
	Outputs  []string          `json:"outputs"`
	Known    bool              `json:"outputs_known"`
	Packages []string          `json:"packages,omitempty"`
	Flags    string            `json:"flags,omitempty"`
	Go       bool              `json:"go,omitempty"`
	Defaults bool              `json:"default_inputs,omitempty"`
	Deferred []deferredInput   `json:"deferred_inputs,omitempty"`
}

type deferredInput struct {
	Mode    string   `json:"mode"`
	Globs   []string `json:"globs"`
	From    []string `json:"from,omitempty"`
	Outputs []string `json:"outputs,omitempty"`
}

func deferredOf(s port.Step) []deferredInput {
	out := make([]deferredInput, 0, len(s.Deferred))
	for _, d := range s.Deferred {
		out = append(out, deferredInput{Mode: d.Mode, Globs: d.Globs, From: d.From, Outputs: d.Outputs})
	}
	return out
}

// Definition is the digest of a step as the configuration defines it, before it is split or narrowed.
func Definition(s port.Step) string {
	data, err := json.Marshal(definition{
		ID: s.ID, Run: s.Run, Dir: s.Dir, Env: s.Env, Declared: s.Declared, Relayed: s.PassThrough, Strict: s.EnvStrict, Needs: s.Needs, Locks: s.Locks, Timeout: int64(s.Timeout),
		Isolate: s.Isolate, Inputs: s.Inputs, Outputs: s.Outputs, Known: s.OutputsSet, Packages: goPackages(s), Flags: goFlags(s), Go: s.Go != nil, Defaults: s.DefaultInputs,
		Deferred: deferredOf(s),
	})
	if err != nil {
		return ""
	}
	return cache.Digest(data)
}

func goPackages(s port.Step) []string {
	if s.Go == nil {
		return nil
	}
	return s.Go.Packages
}

func goFlags(s port.Step) string {
	if s.Go == nil {
		return ""
	}
	return s.Go.Flags
}
