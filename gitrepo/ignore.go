package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
)

const notIgnored = 1

// Ignored returns the paths, relative to dir and slash-separated, that git ignores; a tracked path is never ignored.
func (Repo) Ignored(ctx context.Context, dir string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	cmd := exec.CommandContext(ctx, "git", "check-ignore", "--stdin", "-z")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(strings.Join(paths, "\x00") + "\x00")
	return nulList(cmd, "git check-ignore")
}

// WorktreeFiles lists the slash-separated paths, relative to root, of tracked files and untracked files git does not ignore under dir.
// A tracked file removed from the worktree is still listed.
func (Repo) WorktreeFiles(ctx context.Context, root, dir string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "git", "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	cmd.Dir = filepath.Join(root, filepath.FromSlash(dir))
	rels, err := nulList(cmd, "git ls-files")
	if err != nil || dir == "" || dir == "." {
		return rels, err
	}
	for i, r := range rels {
		rels[i] = path.Join(dir, r)
	}
	return rels, nil
}

// TrackedFiles lists the slash-separated paths, relative to dir, of the files git tracks under dir, staged additions included.
func (Repo) TrackedFiles(ctx context.Context, dir string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "git", "ls-files", "-z", "--cached")
	cmd.Dir = dir
	return nulList(cmd, "git ls-files --cached")
}

// IgnoredTree returns the ignored untracked paths under dir, relative to it; a wholly ignored directory ends in a slash.
func (Repo) IgnoredTree(ctx context.Context, dir string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "git", "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	cmd.Dir = dir
	return nulList(cmd, "git ls-files --ignored")
}

func nulList(cmd *exec.Cmd, what string) ([]string, error) {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == notIgnored && len(out) == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", what, err, strings.TrimSpace(stderr.String()))
	}
	var paths []string
	for p := range strings.SplitSeq(string(out), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}
