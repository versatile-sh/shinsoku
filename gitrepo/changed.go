package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
)

// Changed lists the files, relative to dir, changed from the merge base of from and to; an empty to means HEAD plus the
// working tree. Renames list both paths; a shallow clone without the history returns port.ErrShallow. It runs git.
func (Repo) Changed(ctx context.Context, dir, from, to string) ([]string, error) {
	if to != "" {
		return diffNames(ctx, dir, from+"..."+to)
	}
	base, err := mergeBase(ctx, dir, from, "HEAD")
	if err != nil {
		return nil, err
	}
	changed, err := diffNames(ctx, dir, base)
	if err != nil {
		return nil, err
	}
	out, err := neutralGit(ctx, dir, "ls-files", "--others", "--exclude-standard", "-z").Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files: %w", err)
	}
	return unique(slices.Concat(changed, splitNUL(out))), nil
}

// MergeBase returns the commit from and to share, the one Changed compares with. It runs git.
func (Repo) MergeBase(ctx context.Context, dir, from, to string) (string, error) {
	return mergeBase(ctx, dir, from, to)
}

func mergeBase(ctx context.Context, dir, from, to string) (string, error) {
	out, err := neutralGit(ctx, dir, "merge-base", from, to).Output()
	if err == nil {
		return strings.TrimSpace(string(out)), nil
	}
	return "", rangeError(ctx, dir, from, err)
}

func diffNames(ctx context.Context, dir, rev string) ([]string, error) {
	out, err := neutralGit(ctx, dir, "diff", "--name-only", "--no-renames", "--relative", "-z", rev, "--").Output()
	if err != nil {
		return nil, rangeError(ctx, dir, rev, err)
	}
	return unique(splitNUL(out)), nil
}

func rangeError(ctx context.Context, dir, rev string, err error) error {
	if shallow, _ := neutralGit(ctx, dir, "rev-parse", "--is-shallow-repository").Output(); bytes.HasPrefix(shallow, []byte("true")) {
		return fmt.Errorf("%w: %s cannot be compared with HEAD", port.ErrShallow, rev)
	}
	detail := ""
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		detail = ": " + strings.TrimSpace(string(ee.Stderr))
	}
	return fmt.Errorf("git cannot compare %s%s (fix: name a branch, tag or commit that exists, for example main or HEAD~1)", rev, detail)
}

func splitNUL(out []byte) []string {
	var files []string
	for _, f := range bytes.Split(out, []byte{0}) {
		if len(f) > 0 {
			files = append(files, string(f))
		}
	}
	return files
}

func unique(files []string) []string {
	slices.Sort(files)
	return slices.Compact(files)
}
