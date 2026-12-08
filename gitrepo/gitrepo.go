// Package gitrepo reads the head commit, the dirty flag and the content hash of a working tree through the git command line.
package gitrepo

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

// Repo implements port.Repo; with Now and Environ set it reads a plain repository in process and runs the git on PATH for
// anything else, and a hash made by one call spares the next from re-reading files unchanged for 2 seconds.
type Repo struct {
	Now     port.Clock
	Environ []string
}

var ignoreState = []string{":(exclude).shinsoku", ":(exclude).vtc"}

// Head returns the short head commit ("" before the first commit), whether the tree has changes (.shinsoku and .vtc never count)
// and the content hash of the tree, outside symlink targets included ("" when it cannot be made); ok is false outside git.
func (r Repo) Head(ctx context.Context, dir string) (schema.Git, bool) {
	snap, err := r.inProcess(dir)
	if err != nil {
		var ok bool
		if snap, ok = probe(ctx, dir); !ok {
			return r.headSerially(ctx, dir)
		}
	}
	out := schema.Git{Head: snap.head}
	st, err := snap.listing()
	out.Dirty = err != nil || st.dirty
	if err != nil {
		out.TreeError = err.Error()
		return out, true
	}
	hash, err := tree(ctx, dir, 0, st, r.now(), &snap)
	if err != nil {
		out.TreeError = err.Error()
		return out, true
	}
	out.Tree = hash
	return out, true
}

func (r Repo) inProcess(dir string) (snapshot, error) {
	if r.Now == nil || r.Environ == nil {
		return snapshot{}, fallback("no clock or environment")
	}
	return native(dir, r.Now(), r.Environ)
}

func (r Repo) headSerially(ctx context.Context, dir string) (schema.Git, bool) {
	if !r.IsRepo(ctx, dir) {
		return schema.Git{}, false
	}
	var out schema.Git
	if head, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--short", "HEAD").Output(); err == nil {
		out.Head = strings.TrimSpace(string(head))
	}
	st, err := status(ctx, dir, ignoreState...)
	out.Dirty = err != nil || st.dirty
	if err != nil {
		out.TreeError = err.Error()
		return out, true
	}
	hash, err := tree(ctx, dir, 0, st, r.now(), nil)
	if err != nil {
		out.TreeError = err.Error()
		return out, true
	}
	out.Tree = hash
	return out, true
}

const nestedDepth = 8

var neutral = []string{
	"-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-c", "core.autocrlf=false",
	"-c", "core.safecrlf=false", "-c", "core.symlinks=true", "-c", "core.fileMode=true", "-c", "core.ignorecase=false",
}

func neutralGit(ctx context.Context, dir string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, "git", slices.Concat([]string{"--no-optional-locks", "-C", dir}, neutral, args)...)
}

type listing struct {
	dirty     bool
	untracked []string
	ignored   []string
}

func statusCmd(ctx context.Context, dir string, exclude ...string) *exec.Cmd {
	args := append([]string{"status", "--porcelain=v2", "-z", "--untracked-files=all", "--ignored=matching", "--no-renames", "--", ":/"}, exclude...)
	return neutralGit(ctx, dir, args...)
}

func status(ctx context.Context, dir string, exclude ...string) (listing, error) {
	return parseStatus(statusCmd(ctx, dir, exclude...).Output())
}

func parseStatus(out []byte, err error) (listing, error) {
	if err != nil {
		return listing{}, fmt.Errorf("git status: %w", err)
	}
	var l listing
	for rec := range strings.SplitSeq(string(out), "\x00") {
		switch {
		case rec == "":
		case strings.HasPrefix(rec, "! "):
			l.ignored = append(l.ignored, rec[2:])
		case strings.HasPrefix(rec, "? "):
			l.dirty = true
			l.untracked = append(l.untracked, strings.TrimSuffix(rec[2:], "/"))
		default:
			l.dirty = true
		}
	}
	return l, nil
}

func goInput(p string) bool {
	if strings.HasSuffix(p, "/") {
		return false
	}
	base := path.Base(p)
	return strings.HasSuffix(base, ".go") || base == "go.mod" || base == "go.sum" || base == "go.work" || base == "go.work.sum"
}

type entry struct {
	mode string
	path string
	sha  []byte
	file string
	link bool
	at   stamp
	seen bool
}

type format struct {
	name string
	new  func() hash.Hash
	size int
}

var formats = map[string]format{
	"sha1":   {"sha1", sha1.New, sha1.Size},
	"sha256": {"sha256", sha256.New, sha256.Size},
}

// LinkObject returns the git object id of a symlink whose target is target, in the object format whose ids have that many
// hex digits; false when no format has ids of that length.
func LinkObject(target string, hexDigits int) (string, bool) {
	for _, f := range formats {
		if f.size*2 == hexDigits {
			h := f.new()
			fmt.Fprintf(h, "blob %d\x00%s", len(target), target)
			return hex.EncodeToString(h.Sum(nil)), true
		}
	}
	return "", false
}

func (r Repo) now() time.Time {
	if r.Now == nil {
		return time.Time{}
	}
	return r.Now()
}

func tree(ctx context.Context, dir string, depth int, st listing, since time.Time, snap *snapshot) (string, error) {
	if depth > nestedDepth {
		return "", fmt.Errorf("repositories nested deeper than %d", nestedDepth)
	}
	var (
		top, prefix string
		f           format
		co          checkout
		err         error
	)
	if snap != nil {
		top, prefix, f, err = snap.layout()
		co = checkoutOf(snap.config)
	} else {
		top, prefix, f, co, err = layout(ctx, dir)
	}
	if err != nil {
		return "", err
	}
	entries, ignored, nested, links, err := walk(ctx, top, prefix, f, st, snap, co)
	if err != nil {
		return "", err
	}
	all := slices.Concat(entries, ignored)
	if err := hashFiles(ctx, f, all, since); err != nil {
		return "", err
	}
	entries, ignored = all[:len(entries)], all[len(entries):]
	root := hex.EncodeToString(writeTree(f, entries))
	for _, e := range ignored {
		links = append(links, fmt.Sprintf("ignored %s %x %s", e.mode, e.sha, e.path))
	}
	if len(nested) == 0 && len(links) == 0 {
		return root, nil
	}
	sum := sha256.New()
	field(sum, root)
	for _, p := range nested {
		hash, err := nestedTree(ctx, p, depth, since)
		if err != nil {
			return "", err
		}
		field(sum, "nested "+hash+" "+p)
	}
	for _, line := range links {
		field(sum, line)
	}
	return "nested-" + hex.EncodeToString(sum.Sum(nil)), nil
}

func field(w io.Writer, s string) {
	fmt.Fprintf(w, "%d:%s", len(s), s)
}

func layout(ctx context.Context, dir string) (top, prefix string, f format, co checkout, err error) {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--path-format=absolute", "--show-toplevel", "--show-object-format", "--show-prefix").Output()
	if err != nil {
		return "", "", format{}, checkout{}, fmt.Errorf("git rev-parse: %w", err)
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	cfg, _ := checkoutCmd(ctx, dir).Output()
	co = checkoutOf(string(cfg))
	top, prefix, f, err = checkedLayout(lines, co.sparse)
	return top, prefix, f, co, err
}

type checkout struct {
	sparse, plainLinks, foldCase bool
}

func checkoutCmd(ctx context.Context, dir string) *exec.Cmd {
	return exec.CommandContext(ctx, "git", "-C", dir, "config", "--bool", "--get-regexp", `^core\.(sparsecheckout|symlinks|ignorecase)$`)
}

func checkoutOf(out string) checkout {
	var co checkout
	for line := range strings.SplitSeq(out, "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "core.sparsecheckout":
			co.sparse = value == "true"
		case "core.symlinks":
			co.plainLinks = value == "false"
		case "core.ignorecase":
			co.foldCase = value == "true"
		}
	}
	return co
}

func checkedLayout(lines []string, sparse bool) (top, prefix string, f format, err error) {
	if len(lines) < 2 {
		return "", "", format{}, fmt.Errorf("git rev-parse printed %q", strings.Join(lines, "\n"))
	}
	f, ok := formats[lines[1]]
	if !ok {
		return "", "", format{}, fmt.Errorf("the object format %q is not one shinsoku can hash", lines[1])
	}
	if len(lines) > 2 {
		prefix = lines[2]
	}
	if sparse {
		return "", "", format{}, fmt.Errorf("%s is a sparse checkout, whose files outside the cone are not on disk, so its tree cannot be proved", lines[0])
	}
	return lines[0], prefix, f, nil
}

func skippedState(p, prefix string) bool {
	for _, name := range []string{".shinsoku", ".vtc"} {
		state := prefix + name
		if p == state || strings.HasPrefix(p, state+"/") {
			return true
		}
	}
	return false
}

func walk(ctx context.Context, top, prefix string, f format, st listing, snap *snapshot, co checkout) (entries, ignored []entry, nested, links []string, err error) {
	var (
		paths []string
		index map[string]staged
	)
	switch {
	case snap != nil && snap.native != nil:
		paths, index = snap.native.paths, map[string]staged{}
	case snap != nil:
		paths, index, err = parseStaged(snap.staged.out, snap.staged.err)
	default:
		paths, index, err = listed(ctx, top)
	}
	if err == nil && co.foldCase && (snap == nil || snap.native == nil) {
		err = sameOnDisk(top, paths)
	}
	if err != nil {
		return nil, nil, nil, nil, err
	}
	leaves := map[string]bool{}
	for _, p := range slices.Compact(slices.Sorted(slices.Values(slices.Concat(paths, st.untracked)))) {
		if skippedState(p, prefix) || under(leaves, p) {
			continue
		}
		full := filepath.Join(top, p)
		fi, err := snap.lstat(p, full)
		if err == nil && !fi.IsDir() {
			leaves[p] = true
		}
		switch {
		case err != nil:
			continue
		case co.plainLinks && index[p].mode == "120000" && fi.Mode()&os.ModeSymlink == 0:
			return nil, nil, nil, nil, fmt.Errorf("%s is a symlink in git and a plain file on disk (core.symlinks is false); turn symlinks on and check it out again", p)
		case fi.Mode()&os.ModeSymlink != 0:
			entries = append(entries, entry{mode: "120000", path: p, file: full, link: true, sha: snap.knownSHA(p, f, fi)})
			line, err := outsideLink(top, p)
			if err != nil {
				return nil, nil, nil, nil, err
			}
			if line != "" {
				links = append(links, line)
			}
		case fi.IsDir():
			ix, tracked := index[p]
			sha, tracked := ix.sha, tracked && ix.mode == "160000"
			if isTop(ctx, full) {
				head, err := exec.CommandContext(ctx, "git", "-C", full, "rev-parse", "HEAD").Output()
				if err != nil {
					return nil, nil, nil, nil, fmt.Errorf("the nested repository %s has no commit, so its tree cannot be proved", p)
				}
				sha, tracked = strings.TrimSpace(string(head)), true
			}
			if !tracked {
				continue
			}
			raw, err := hex.DecodeString(sha)
			if err != nil || len(raw) != f.size {
				return nil, nil, nil, nil, fmt.Errorf("the nested repository %s has the commit %q, not a %s id", p, sha, f.name)
			}
			entries = append(entries, entry{mode: "160000", path: p, sha: raw})
			nested = append(nested, full)
		case fi.Mode().IsRegular():
			at, seen := stampOf(f.name, fi)
			entries = append(entries, entry{mode: fileMode(fi), path: p, file: full, at: at, seen: seen, sha: snap.knownSHA(p, f, fi)})
		}
	}
	for _, p := range st.ignored {
		if !goInput(p) || under(leaves, p) {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(top, p)); err == nil && fi.Mode().IsRegular() {
			at, seen := stampOf(f.name, fi)
			ignored = append(ignored, entry{mode: fileMode(fi), path: p, file: filepath.Join(top, p), at: at, seen: seen})
		}
	}
	slices.Sort(links)
	return entries, ignored, nested, links, nil
}

func fileMode(fi os.FileInfo) string {
	if fi.Mode().Perm()&0o100 != 0 {
		return "100755"
	}
	return "100644"
}

func under(leaves map[string]bool, p string) bool {
	for i := range len(p) {
		if p[i] == '/' && leaves[p[:i]] {
			return true
		}
	}
	return false
}

func isTop(ctx context.Context, dir string) bool {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	return err == nil && filepath.Clean(strings.TrimSpace(string(out))) == filepath.Clean(dir)
}

func stagedCmd(ctx context.Context, dir string) *exec.Cmd {
	return neutralGit(ctx, dir, "ls-files", "-z", "--stage", "--full-name", "--", ":/")
}

type staged struct {
	mode, sha string
}

func listed(ctx context.Context, top string) ([]string, map[string]staged, error) {
	return parseStaged(stagedCmd(ctx, top).Output())
}

func parseStaged(out []byte, err error) ([]string, map[string]staged, error) {
	if err != nil {
		return nil, nil, fmt.Errorf("git ls-files --stage: %w", err)
	}
	index := map[string]staged{}
	var paths []string
	for line := range strings.SplitSeq(string(out), "\x00") {
		meta, p, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		if fields := strings.Fields(meta); len(fields) == 3 && (fields[0] == "160000" || fields[0] == "120000") {
			index[p] = staged{mode: fields[0], sha: fields[1]}
		}
		paths = append(paths, p)
	}
	return paths, index, nil
}

func sameOnDisk(top string, paths []string) error {
	folded := make(map[string]string, len(paths))
	for _, p := range paths {
		key := strings.ToLower(p)
		other, ok := folded[key]
		if !ok {
			folded[key] = p
			continue
		}
		if other == p {
			continue
		}
		a, aerr := os.Lstat(filepath.Join(top, other))
		b, berr := os.Lstat(filepath.Join(top, p))
		if aerr == nil && berr == nil && os.SameFile(a, b) {
			return fmt.Errorf("%s and %s differ only by case and this file system holds one file for both; rename one of them", other, p)
		}
	}
	return nil
}

func hashFiles(ctx context.Context, f format, entries []entry, since time.Time) error {
	var jobs []int
	for i := range entries {
		e := &entries[i]
		if e.file == "" || e.sha != nil {
			continue
		}
		if e.seen {
			if sha, ok := remembered(e.file, e.at); ok {
				e.sha = sha
				continue
			}
		}
		jobs = append(jobs, i)
	}
	workers := min(runtime.GOMAXPROCS(0), len(jobs))
	next := make(chan int)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			buf := make([]byte, 64<<10)
			for i := range next {
				if errs[w] == nil {
					entries[i].sha, errs[w] = blob(f, entries[i], buf)
					if errs[w] == nil && entries[i].seen {
						remember(entries[i].file, entries[i].at, entries[i].sha, since)
					}
				}
			}
		})
	}
	for _, i := range jobs {
		if ctx.Err() != nil {
			break
		}
		next <- i
	}
	close(next)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func blob(f format, e entry, buf []byte) ([]byte, error) {
	h := f.new()
	if e.link {
		target, err := os.Readlink(e.file)
		if err != nil {
			return nil, err
		}
		target = filepath.ToSlash(target)
		fmt.Fprintf(h, "blob %d\x00%s", len(target), target)
		return h.Sum(nil), nil
	}
	file, err := os.Open(e.file)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	fi, err := file.Stat()
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(h, "blob %d\x00", fi.Size())
	var n int64
	for {
		read, err := file.Read(buf)
		_, _ = h.Write(buf[:read])
		n += int64(read)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if n != fi.Size() {
		return nil, fmt.Errorf("%s changed while it was hashed", e.path)
	}
	return h.Sum(nil), nil
}

type node struct {
	name  string
	mode  string
	sha   []byte
	child map[string]*node
}

func writeTree(f format, entries []entry) []byte {
	root := &node{child: map[string]*node{}}
	for _, e := range entries {
		n := root
		parts := strings.Split(e.path, "/")
		for _, dir := range parts[:len(parts)-1] {
			c, ok := n.child[dir]
			if !ok {
				c = &node{name: dir, mode: "40000", child: map[string]*node{}}
				n.child[dir] = c
			}
			n = c
		}
		name := parts[len(parts)-1]
		n.child[name] = &node{name: name, mode: e.mode, sha: e.sha}
	}
	return root.hash(f)
}

func (n *node) hash(f format) []byte {
	kids := make([]*node, 0, len(n.child))
	for _, c := range n.child {
		if c.child != nil {
			c.sha = c.hash(f)
		}
		kids = append(kids, c)
	}
	slices.SortFunc(kids, func(a, b *node) int { return strings.Compare(a.key(), b.key()) })
	var body bytes.Buffer
	for _, c := range kids {
		body.WriteString(c.mode + " " + c.name + "\x00")
		body.Write(c.sha)
	}
	h := f.new()
	h.Write([]byte("tree " + strconv.Itoa(body.Len()) + "\x00"))
	h.Write(body.Bytes())
	return h.Sum(nil)
}

func (n *node) key() string {
	if n.child != nil {
		return n.name + "/"
	}
	return n.name
}

func outsideLink(top, p string) (string, error) {
	root, err := filepath.EvalSymlinks(top)
	if err != nil {
		return "", err
	}
	target, err := filepath.EvalSymlinks(filepath.Join(top, p))
	if err != nil {
		return "missing " + p, nil
	}
	if rel, err := filepath.Rel(root, target); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", nil
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("the symlink %s points outside the repository to %s, which is not a regular file, so the tree cannot be proved", p, target)
	}
	file, err := os.Open(target)
	if err != nil {
		return "", err
	}
	defer file.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, file); err != nil {
		return "", err
	}
	return fmt.Sprintf("outside %s %s", hex.EncodeToString(sum.Sum(nil)), p), nil
}

func nestedTree(ctx context.Context, p string, depth int, since time.Time) (string, error) {
	var top string
	if out, err := exec.CommandContext(ctx, "git", "-C", p, "rev-parse", "--show-toplevel").Output(); err == nil {
		top = filepath.Clean(strings.TrimSpace(string(out)))
	}
	if top != filepath.Clean(p) {
		return "unchecked-out", nil
	}
	st, err := status(ctx, p)
	if err != nil {
		return "", err
	}
	return tree(ctx, p, depth+1, st, since, nil)
}

// AddWorktree checks HEAD of the repository at dir out into a new detached worktree at path.
func (Repo) AddWorktree(ctx context.Context, dir, path string) error {
	return git(ctx, dir, "worktree", "add", "--detach", "--quiet", path, "HEAD")
}

// RemoveWorktree deletes the worktree at path and its administrative files.
func (Repo) RemoveWorktree(ctx context.Context, dir, path string) error {
	return git(ctx, dir, "worktree", "remove", "--force", path)
}

func git(ctx context.Context, dir string, args ...string) error {
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// IsRepo reports whether dir is inside a git working tree.
func (Repo) IsRepo(ctx context.Context, dir string) bool {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--is-inside-work-tree").Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

// Prefix returns the path of dir relative to the top of its working tree, with a trailing slash, or "" at the top.
func (Repo) Prefix(ctx context.Context, dir string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-prefix").Output()
	if err != nil {
		return "", fmt.Errorf("git rev-parse --show-prefix: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

type output struct {
	out []byte
	err error
}

type snapshot struct {
	native *nativeState
	head   string
	lines  []string
	config string
	status output
	staged output
}

func (s snapshot) layout() (top, prefix string, f format, err error) {
	if s.native != nil {
		return s.native.top, s.native.prefix, s.native.f, nil
	}
	return checkedLayout(s.lines, checkoutOf(s.config).sparse)
}

func (s snapshot) listing() (listing, error) {
	if s.native != nil {
		return s.native.list, nil
	}
	return parseStatus(s.status.out, s.status.err)
}

func (s *snapshot) lstat(p, full string) (os.FileInfo, error) {
	if s != nil && s.native != nil {
		if k, ok := s.native.known[p]; ok && k.info != nil {
			return k.info, nil
		}
	}
	return os.Lstat(full)
}

func (s *snapshot) knownSHA(p string, f format, fi os.FileInfo) []byte {
	if s == nil || s.native == nil {
		return nil
	}
	k, ok := s.native.known[p]
	if !ok {
		return nil
	}
	if at, seen := stampOf(f.name, fi); !seen || at != k.at {
		return nil
	}
	return k.sha
}

func probe(ctx context.Context, dir string) (snapshot, bool) {
	var (
		wg                sync.WaitGroup
		snap              snapshot
		layoutOut, config output
	)
	rev := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--is-inside-work-tree", "--path-format=absolute", "--show-toplevel", "--show-object-format", "--show-prefix", "--short", "HEAD")
	cfg := checkoutCmd(ctx, dir)
	st, ls := statusCmd(ctx, dir, ignoreState...), stagedCmd(ctx, dir)
	for _, job := range []struct {
		cmd *exec.Cmd
		dst *output
	}{{rev, &layoutOut}, {cfg, &config}, {st, &snap.status}, {ls, &snap.staged}} {
		wg.Go(func() {
			out, err := job.cmd.Output()
			*job.dst = output{out, err}
		})
	}
	wg.Wait()
	lines := strings.Split(string(layoutOut.out), "\n")
	if len(lines) < 5 || lines[0] != "true" {
		return snapshot{}, false
	}
	if layoutOut.err == nil {
		if len(lines) != 6 || lines[5] != "" {
			return snapshot{}, false
		}
		snap.head = lines[4]
	} else if exit := new(exec.ExitError); !errors.As(layoutOut.err, &exit) || lines[4] != "" {
		return snapshot{}, false
	}
	snap.lines = lines[1:4]
	snap.config = string(config.out)
	return snap, true
}
