// Package gitrepo reads the head commit, the dirty flag, the content hash and the changed files of a working tree through the git command line.
package gitrepo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

// Repo implements port.Repo with the git found on PATH.
type Repo struct{}

const ignoreState = ":(exclude).shinsoku"

// Head returns the short head commit ("" before the first commit), whether the tree has changes (.shinsoku never counts)
// and the content hash of the tree, outside symlink targets included ("" when it cannot be made); ok is false outside git.
func (r Repo) Head(ctx context.Context, dir string) (schema.Git, bool) {
	if !r.IsRepo(ctx, dir) {
		return schema.Git{}, false
	}
	var out schema.Git
	if head, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--short", "HEAD").Output(); err == nil {
		out.Head = strings.TrimSpace(string(head))
	}
	status, err := exec.CommandContext(ctx, "git", "--no-optional-locks", "-C", dir, "status", "--porcelain", "--", ":/", ignoreState).Output()
	out.Dirty = err != nil || len(strings.TrimSpace(string(status))) > 0
	if hash, err := tree(ctx, dir, 0); err == nil {
		out.Tree = hash
	}
	return out, true
}

const nestedDepth = 8

func tree(ctx context.Context, dir string, depth int) (string, error) {
	if depth > nestedDepth {
		return "", fmt.Errorf("repositories nested deeper than %d", nestedDepth)
	}
	paths, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--path-format=absolute", "--git-path", "index", "--git-path", "objects").Output()
	if err != nil {
		return "", fmt.Errorf("git rev-parse --git-path: %w", err)
	}
	index, objects, _ := strings.Cut(strings.TrimSpace(string(paths)), "\n")
	scratch, err := os.MkdirTemp("", "shinsoku-tree-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(scratch)
	env, err := scratchIndex(ctx, strings.TrimSpace(index), strings.TrimSpace(objects), scratch)
	if err != nil {
		return "", err
	}
	if err := clearFlags(ctx, dir, env); err != nil {
		return "", err
	}
	if out, err := gitEnv(ctx, dir, env, "add", "--all", "--", ":/"); err != nil {
		return "", fmt.Errorf("git add into a temporary index: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if out, err := gitEnv(ctx, dir, env, "rm", "-r", "-q", "--cached", "--ignore-unmatch", "--", ".shinsoku"); err != nil {
		return "", fmt.Errorf("git rm --cached .shinsoku from a temporary index: %w: %s", err, strings.TrimSpace(string(out)))
	}
	write := exec.CommandContext(ctx, "git", "-C", dir, "write-tree")
	write.Env = env
	out, err := write.Output()
	if err != nil {
		return "", fmt.Errorf("git write-tree: %w", err)
	}
	top := strings.TrimSpace(string(out))
	nested, links, err := special(ctx, dir, env)
	if err != nil {
		return "", err
	}
	if len(nested) == 0 && len(links) == 0 {
		return top, nil
	}
	sum := sha256.New()
	fmt.Fprintf(sum, "%s\n", top)
	for _, path := range nested {
		hash, err := nestedTree(ctx, path, depth)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(sum, "%s %s\n", hash, path)
	}
	for _, line := range links {
		fmt.Fprintln(sum, line)
	}
	return "nested-" + hex.EncodeToString(sum.Sum(nil)), nil
}

func scratchIndex(ctx context.Context, index, objects, scratch string) ([]string, error) {
	f, err := os.CreateTemp(scratch, "index-*")
	if err != nil {
		return nil, err
	}
	tmp := f.Name()
	data, err := os.ReadFile(filepath.Clean(index))
	if err == nil {
		_, err = f.Write(data)
	}
	if cerr := f.Close(); cerr != nil {
		return nil, cerr
	}
	if err != nil || len(data) == 0 {
		if rerr := os.Remove(tmp); rerr != nil {
			return nil, rerr
		}
	}
	odb := filepath.Join(scratch, "objects")
	if err := os.Mkdir(odb, 0o700); err != nil {
		return nil, err
	}
	env := exec.CommandContext(ctx, "git").Environ()
	alternates := objects
	for _, kv := range env {
		if prev, ok := strings.CutPrefix(kv, "GIT_ALTERNATE_OBJECT_DIRECTORIES="); ok && prev != "" {
			alternates += string(os.PathListSeparator) + prev
		}
	}
	return append(env, "GIT_INDEX_FILE="+tmp, "GIT_OBJECT_DIRECTORY="+odb, "GIT_ALTERNATE_OBJECT_DIRECTORIES="+alternates), nil
}

func gitEnv(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = env
	return cmd.CombinedOutput()
}

func clearFlags(ctx context.Context, dir string, env []string) error {
	ls := exec.CommandContext(ctx, "git", "-C", dir, "ls-files", "-v", "-z", "--", ":/")
	ls.Env = env
	out, err := ls.Output()
	if err != nil {
		return fmt.Errorf("git ls-files -v: %w", err)
	}
	var assumed, skipped []string
	for entry := range strings.SplitSeq(string(out), "\x00") {
		if len(entry) < 3 {
			continue
		}
		tag, path := entry[0], entry[2:]
		if tag >= 'a' && tag <= 'z' {
			assumed = append(assumed, path)
		}
		if tag == 'S' || tag == 's' {
			skipped = append(skipped, path)
		}
	}
	for flag, list := range map[string][]string{"--no-assume-unchanged": assumed, "--no-skip-worktree": skipped} {
		if len(list) == 0 {
			continue
		}
		cmd := exec.CommandContext(ctx, "git", "-C", dir, "update-index", flag, "-z", "--stdin")
		cmd.Env, cmd.Stdin = env, strings.NewReader(strings.Join(list, "\x00")+"\x00")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git update-index %s in a temporary index: %w: %s", flag, err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

func special(ctx context.Context, dir string, env []string) (nested, links []string, err error) {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return nil, nil, fmt.Errorf("git rev-parse --show-toplevel: %w", err)
	}
	top := strings.TrimSpace(string(out))
	ls := exec.CommandContext(ctx, "git", "-C", dir, "ls-files", "--stage", "-z", "--full-name", "--", ":/")
	ls.Env = env
	staged, err := ls.Output()
	if err != nil {
		return nil, nil, fmt.Errorf("git ls-files --stage: %w", err)
	}
	for entry := range strings.SplitSeq(string(staged), "\x00") {
		meta, path, ok := strings.Cut(entry, "\t")
		switch {
		case !ok:
		case strings.HasPrefix(meta, "160000 "):
			nested = append(nested, filepath.Join(top, path))
		case strings.HasPrefix(meta, "120000 "):
			line, err := outsideLink(top, path)
			if err != nil {
				return nil, nil, err
			}
			if line != "" {
				links = append(links, line)
			}
		}
	}
	slices.Sort(nested)
	slices.Sort(links)
	return nested, links, nil
}

func outsideLink(top, path string) (string, error) {
	root, err := filepath.EvalSymlinks(top)
	if err != nil {
		return "", err
	}
	target, err := filepath.EvalSymlinks(filepath.Join(top, path))
	if err != nil {
		return "missing " + path, nil
	}
	if rel, err := filepath.Rel(root, target); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", nil
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("the symlink %s points outside the repository to %s, which is not a regular file, so the tree cannot be proved", path, target)
	}
	f, err := os.Open(target)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("outside %s %s", hex.EncodeToString(sum.Sum(nil)), path), nil
}

func nestedTree(ctx context.Context, path string, depth int) (string, error) {
	var top string
	if out, err := exec.CommandContext(ctx, "git", "-C", path, "rev-parse", "--show-toplevel").Output(); err == nil {
		top = filepath.Clean(strings.TrimSpace(string(out)))
	}
	if top != filepath.Clean(path) {
		return "unchecked-out", nil
	}
	return tree(ctx, path, depth+1)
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

// Changes lists the files changed between the merge base of since and HEAD, plus staged, unstaged and untracked ones, relative to dir.
// An unknown revision is an error wrapping port.ErrInvalid; a missing merge base leaves the change unknown.
func (Repo) Changes(ctx context.Context, dir, since string) (port.Changes, error) {
	top, err := output(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return port.Changes{}, fmt.Errorf("--since needs a git repository, and %s is not one: %w", dir, port.ErrInvalid)
	}
	top = strings.TrimSpace(top)
	if _, err := output(ctx, dir, "rev-parse", "--verify", "--quiet", since+"^{commit}"); err != nil {
		return port.Changes{}, fmt.Errorf("--since %q is not a commit of this repository (fix: fetch it, or name a branch, tag or commit): %w", since, port.ErrInvalid)
	}
	base, ok := mergeBase(ctx, dir, since)
	if !ok {
		return port.Changes{Unknown: fmt.Sprintf("%s and HEAD have no merge base (a shallow clone or unrelated histories)", since)}, nil
	}
	diff, err := output(ctx, top, "diff", "--name-only", "-z", "--no-renames", "--no-relative", "--no-ext-diff", base, "--")
	if err != nil {
		return port.Changes{}, err
	}
	untracked, err := output(ctx, top, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return port.Changes{}, err
	}
	realTop, err := filepath.EvalSymlinks(top)
	if err != nil {
		return port.Changes{}, err
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return port.Changes{}, err
	}
	out := port.Changes{Base: base}
	seen := map[string]bool{}
	for _, p := range append(strings.Split(diff, "\x00"), strings.Split(untracked, "\x00")...) {
		if p == "" {
			continue
		}
		rel, err := filepath.Rel(realDir, filepath.Join(realTop, filepath.FromSlash(p)))
		if err != nil {
			return port.Changes{}, err
		}
		rel = filepath.ToSlash(rel)
		if !seen[rel] {
			seen[rel] = true
			out.Files = append(out.Files, rel)
		}
	}
	slices.Sort(out.Files)
	return out, nil
}

func mergeBase(ctx context.Context, dir, since string) (string, bool) {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "merge-base", since, "HEAD").Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

func output(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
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

// DefaultBranch names the branch a change is measured against: the HEAD of origin when it is known, else main, else master.
func (Repo) DefaultBranch(ctx context.Context, dir string) (string, error) {
	if out, err := output(ctx, dir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil && strings.TrimSpace(out) != "" {
		return strings.TrimSpace(out), nil
	}
	for _, name := range []string{"main", "master"} {
		if _, err := output(ctx, dir, "rev-parse", "--verify", "--quiet", name+"^{commit}"); err == nil {
			return name, nil
		}
	}
	return "", fmt.Errorf("no default branch found: origin/HEAD is not set and there is no main or master (fix: pass --base <rev>): %w", port.ErrInvalid)
}
