// Package artifact finds the files a step declares as outputs and puts a stored set of them back on disk: every file or none,
// nothing outside the project, and no file of the output set left that the stored set does not hold.
package artifact

import (
	"crypto/sha256"
	"encoding/hex"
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
	"github.com/versatile-sh/shinsoku/port"
)

// ErrOutside is returned for an output glob or a stored path that reaches outside the project.
var ErrOutside = errors.New("outside the project")

// ErrMode is returned for a stored file whose mode carries bits beyond the permission bits, such as setuid.
var ErrMode = errors.New("special file mode")

// ErrUnproduced is returned for an output file the run did not write.
var ErrUnproduced = errors.New("not written by the run")

// Found is one file of an output set: its path under the project, where it is and its mode.
type Found struct {
	Path string
	Abs  string
	Mode uint32
	Info iofs.FileInfo
}

const restorePrefix = ".shinsoku-restore-"

func skipDir(rel string) bool {
	base := path.Base(rel)
	return base == ".git" || rel == ".shinsoku" || rel == ".vtc"
}

func roots(globs []string) ([]string, error) {
	var out []string
	for _, g := range globs {
		body := strings.TrimPrefix(strings.TrimSpace(g), "./")
		if strings.HasPrefix(body, "!") {
			continue
		}
		segs := strings.Split(strings.TrimSuffix(body, "/"), "/")
		if slices.Contains(segs, "..") || strings.HasPrefix(body, "/") {
			return nil, fmt.Errorf("the output glob %q: %w", g, ErrOutside)
		}
		i := slices.IndexFunc(segs, func(s string) bool { return strings.ContainsAny(s, "*?[") })
		if i < 0 {
			i = len(segs)
		}
		out = append(out, path.Join(segs[:i]...))
	}
	return out, nil
}

// Find lists the regular files under root that globs select, by path. A symlink or another special file in the set is an error.
func Find(root string, globs []string) ([]Found, error) {
	pats, err := affect.Compile(globs)
	if err != nil {
		return nil, err
	}
	starts, err := roots(globs)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []Found
	for _, start := range starts {
		abs := filepath.Join(root, filepath.FromSlash(start))
		if _, err := os.Lstat(abs); errors.Is(err, iofs.ErrNotExist) {
			continue
		}
		err := filepath.WalkDir(abs, func(p string, d iofs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if skipDir(rel) {
					return filepath.SkipDir
				}
				return nil
			}
			if ok, _ := pats.Match(rel); !ok || seen[rel] || strings.HasPrefix(d.Name(), restorePrefix) {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("output %s is not a regular file (a symlink or device cannot be stored)", rel)
			}
			seen[rel] = true
			out = append(out, Found{Path: rel, Abs: p, Mode: uint32(info.Mode().Perm()), Info: info})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	slices.SortFunc(out, func(a, b Found) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

// Stamp is the size and modification time of a file when a run began.
type Stamp struct {
	Size int64
	Time time.Time
}

// Snapshot records the stamp of every file of found, by path.
func Snapshot(found []Found) map[string]Stamp {
	out := make(map[string]Stamp, len(found))
	for _, f := range found {
		if info, err := os.Lstat(f.Abs); err == nil {
			out[f.Path] = Stamp{Size: info.Size(), Time: info.ModTime()}
		}
	}
	return out
}

// Unwritten returns an error naming the first file of found that has the stamp it had before the run: no run of the step wrote it.
func Unwritten(found []Found, before map[string]Stamp) error {
	for _, f := range found {
		was, existed := before[f.Path]
		if !existed {
			continue
		}
		info, err := os.Lstat(f.Abs)
		if err != nil {
			return err
		}
		if info.Size() == was.Size && info.ModTime().Equal(was.Time) {
			return fmt.Errorf("%s: %w (it was there before the run and is unchanged; fix: have the task rebuild it or remove it first)", f.Path, ErrUnproduced)
		}
	}
	return nil
}

func safeDir(root, rel string) (string, error) {
	cur := root
	for _, seg := range strings.Split(path.Dir(rel), "/") {
		if seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		switch {
		case errors.Is(err, iofs.ErrNotExist):
			if err := os.Mkdir(cur, 0o750); err != nil {
				return "", err
			}
		case err != nil:
			return "", err
		case info.Mode()&iofs.ModeSymlink != 0 || !info.IsDir():
			return "", fmt.Errorf("%s is not a plain folder: %w", filepath.ToSlash(cur), ErrOutside)
		}
	}
	return filepath.Join(root, filepath.FromSlash(rel)), nil
}

func validate(globs []string, files []port.OutputFile) error {
	pats, err := affect.Compile(globs)
	if err != nil {
		return err
	}
	for _, f := range files {
		clean := path.Clean(f.Path)
		if clean != f.Path || clean == "." || path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") || strings.ContainsAny(f.Path, `\:`) {
			return fmt.Errorf("stored path %q: %w", f.Path, ErrOutside)
		}
		if ok, _ := pats.Match(f.Path); !ok {
			return fmt.Errorf("stored path %q is not in the task's outputs: %w", f.Path, ErrOutside)
		}
		if f.Mode&^0o777 != 0 {
			return fmt.Errorf("stored path %q has mode %o, beyond the permission bits: %w", f.Path, f.Mode, ErrMode)
		}
	}
	return nil
}

// Restore writes files under root, each read through open(i) and checked against its digest, and removes the files of the
// output set globs that files do not hold. Nothing is removed unless every file was staged first.
func Restore(root string, globs []string, files []port.OutputFile, open func(i int) (io.ReadCloser, error)) error {
	if err := validate(globs, files); err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, f := range files {
		keep[f.Path] = true
	}
	staged := make([]string, len(files))
	cleanup := func() {
		for _, t := range staged {
			if t != "" {
				_ = os.Remove(t)
			}
		}
	}
	for i, f := range files {
		dst, err := safeDir(root, f.Path)
		if err != nil {
			cleanup()
			return err
		}
		tmp, err := stage(dst, f, open, i)
		if err != nil {
			cleanup()
			return err
		}
		staged[i] = tmp
	}
	current, err := Find(root, globs)
	if err != nil {
		cleanup()
		return err
	}
	for _, c := range current {
		if !keep[c.Path] {
			if err := os.Remove(c.Abs); err != nil && !errors.Is(err, iofs.ErrNotExist) {
				cleanup()
				return err
			}
		}
	}
	for i, f := range files {
		dst := filepath.Join(root, filepath.FromSlash(f.Path))
		if err := os.Rename(staged[i], dst); err != nil {
			cleanup()
			return err
		}
		staged[i] = ""
	}
	return nil
}

// Digester returns the digest of the regular file abs with stat info, calling compute only when it has none it can trust.
type Digester func(abs string, info iofs.FileInfo, compute func() (string, error)) (string, error)

// Matches reports whether every stored file reads back through open with its digest and the output set globs select exactly those
// files on disk with their stored modes and digests, so a restore would change nothing. Any doubt is false.
func Matches(root string, globs []string, files []port.OutputFile, open func(i int) (io.ReadCloser, error)) bool {
	return MatchesWith(root, globs, files, open, nil)
}

// MatchesWith is Matches that asks dg for the digest of each stored file and output before reading it; nil reads every one.
func MatchesWith(root string, globs []string, files []port.OutputFile, open func(i int) (io.ReadCloser, error), dg Digester) bool {
	if validate(globs, files) != nil {
		return false
	}
	for i, f := range files {
		if !storedIntact(open, i, f.Digest, dg) {
			return false
		}
	}
	current, err := Find(root, globs)
	if err != nil || len(current) != len(files) {
		return false
	}
	byPath := make(map[string]Found, len(current))
	for _, c := range current {
		byPath[c.Path] = c
	}
	for _, f := range files {
		c, ok := byPath[f.Path]
		if !ok || c.Mode != onDisk(f.Mode) || !sameDigest(c, f.Digest, dg) {
			return false
		}
	}
	return true
}

func storedIntact(open func(i int) (io.ReadCloser, error), i int, want string, dg Digester) bool {
	in, err := open(i)
	if err != nil {
		return false
	}
	defer in.Close()
	if f, ok := in.(*os.File); ok && dg != nil {
		if info, err := f.Stat(); err == nil {
			got, err := dg(f.Name(), info, func() (string, error) { return hashOf(f) })
			return err == nil && got == want
		}
	}
	got, err := hashOf(in)
	return err == nil && got == want
}

func sameDigest(c Found, want string, dg Digester) bool {
	if dg != nil && c.Info != nil {
		got, err := dg(c.Abs, c.Info, func() (string, error) { return digestOf(c.Abs) })
		return err == nil && got == want
	}
	got, err := digestOf(c.Abs)
	return err == nil && got == want
}

func digestOf(abs string) (string, error) {
	in, err := os.Open(filepath.Clean(abs))
	if err != nil {
		return "", err
	}
	defer in.Close()
	return hashOf(in)
}

var copyBuffers = sync.Pool{New: func() any { b := make([]byte, 32<<10); return &b }}

func hashOf(in io.Reader) (string, error) {
	h := sha256.New()
	buf := copyBuffers.Get().(*[]byte)
	defer copyBuffers.Put(buf)
	if _, err := io.CopyBuffer(h, struct{ io.Reader }{in}, *buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func stage(dst string, f port.OutputFile, open func(i int) (io.ReadCloser, error), i int) (string, error) {
	in, err := open(i)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(dst), restorePrefix+"*")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, cerr := io.Copy(io.MultiWriter(out, h), in)
	err = errors.Join(cerr, out.Close())
	if err == nil && hex.EncodeToString(h.Sum(nil)) != f.Digest {
		err = fmt.Errorf("stored %s does not match its digest", f.Path)
	}
	if err == nil {
		err = os.Chmod(out.Name(), iofs.FileMode(f.Mode))
	}
	if err != nil {
		_ = os.Remove(out.Name())
		return "", err
	}
	return out.Name(), nil
}
