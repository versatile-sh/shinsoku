// Package gitrepo reads the head commit, the dirty flag and the content hash of a working tree through the git command line.
package gitrepo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/versatile-sh/gate-engine/schema"
)

// Repo implements port.Repo with the git found on PATH.
type Repo struct{}

const ignoreGate = ":(exclude).gate"

// Head returns the short head commit ("" before the first commit), whether the tree has changes (.gate never
// counts) and the content hash of the tree ("" when it cannot be made); ok is false only outside a work tree.
func (r Repo) Head(ctx context.Context, dir string) (schema.Git, bool) {
	if !r.IsRepo(ctx, dir) {
		return schema.Git{}, false
	}
	var out schema.Git
	if head, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--short", "HEAD").Output(); err == nil {
		out.Head = strings.TrimSpace(string(head))
	}
	status, err := exec.CommandContext(ctx, "git", "--no-optional-locks", "-C", dir, "status", "--porcelain", "--", ":/", ignoreGate).Output()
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
	index, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--path-format=absolute", "--git-path", "index").Output()
	if err != nil {
		return "", fmt.Errorf("git rev-parse --git-path index: %w", err)
	}
	tmp, err := os.CreateTemp("", "gate-index-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if data, err := os.ReadFile(strings.TrimSpace(string(index))); err == nil {
		_, err = tmp.Write(data)
		if err != nil {
			_ = tmp.Close()
			return "", err
		}
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if info, err := os.Stat(tmp.Name()); err == nil && info.Size() == 0 {
		_ = os.Remove(tmp.Name())
	}
	add := exec.CommandContext(ctx, "git", "-C", dir, "add", "--all", "--", ":/")
	add.Env = append(add.Environ(), "GIT_INDEX_FILE="+tmp.Name())
	if out, err := add.CombinedOutput(); err != nil {
		return "", fmt.Errorf("git add into a temporary index: %w: %s", err, strings.TrimSpace(string(out)))
	}
	drop := exec.CommandContext(ctx, "git", "-C", dir, "rm", "-r", "-q", "--cached", "--ignore-unmatch", "--", ".gate")
	drop.Env = add.Env
	if out, err := drop.CombinedOutput(); err != nil {
		return "", fmt.Errorf("git rm --cached .gate from a temporary index: %w: %s", err, strings.TrimSpace(string(out)))
	}
	write := exec.CommandContext(ctx, "git", "-C", dir, "write-tree")
	write.Env = add.Env
	out, err := write.Output()
	if err != nil {
		return "", fmt.Errorf("git write-tree: %w", err)
	}
	top := strings.TrimSpace(string(out))
	nested, err := gitlinks(ctx, dir, add.Env)
	if err != nil || len(nested) == 0 {
		return top, err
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
	return "nested-" + hex.EncodeToString(sum.Sum(nil)), nil
}

func gitlinks(ctx context.Context, dir string, env []string) ([]string, error) {
	top, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return nil, fmt.Errorf("git rev-parse --show-toplevel: %w", err)
	}
	ls := exec.CommandContext(ctx, "git", "-C", dir, "ls-files", "--stage", "--full-name", "--", ":/")
	ls.Env = env
	out, err := ls.Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files --stage: %w", err)
	}
	var paths []string
	for line := range strings.Lines(string(out)) {
		meta, path, ok := strings.Cut(strings.TrimRight(line, "\n"), "\t")
		if ok && strings.HasPrefix(meta, "160000 ") {
			paths = append(paths, filepath.Join(strings.TrimSpace(string(top)), path))
		}
	}
	slices.Sort(paths)
	return paths, nil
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
