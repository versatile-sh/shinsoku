package gitrepo

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"
)

// FilesAt reads names, relative to dir, at commit rev in one git process; a name rev lacks, or not in names, is
// fs.ErrNotExist.
func (Repo) FilesAt(ctx context.Context, dir, rev string, names []string) (fs.FS, error) {
	files := revFS{}
	var in bytes.Buffer
	var asked []string
	for _, n := range names {
		if !fs.ValidPath(n) || n == "." || strings.ContainsAny(n, "\n") {
			return nil, &fs.PathError{Op: "open", Path: n, Err: fs.ErrInvalid}
		}
		asked = append(asked, n)
		fmt.Fprintf(&in, "%s:./%s\n", rev, n)
	}
	if len(asked) == 0 {
		return files, nil
	}
	cmd := neutralGit(ctx, dir, "cat-file", "--batch")
	cmd.Stdin = &in
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git cat-file --batch at %s: %w", rev, err)
	}
	r := bufio.NewReader(bytes.NewReader(out))
	for _, n := range asked {
		data, ok, err := batchEntry(r)
		if err != nil {
			return nil, fmt.Errorf("git cat-file --batch at %s, %s: %w", rev, n, err)
		}
		if ok {
			files[n] = data
		}
	}
	return files, nil
}

func batchEntry(r *bufio.Reader) ([]byte, bool, error) {
	head, err := r.ReadString('\n')
	if err != nil {
		return nil, false, err
	}
	fields := strings.Fields(head)
	if len(fields) != 3 {
		return nil, false, nil
	}
	size, err := strconv.Atoi(fields[2])
	if err != nil || size < 0 {
		return nil, false, errors.New("bad object header " + strings.TrimSpace(head))
	}
	data := make([]byte, size+1)
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, false, err
	}
	return data[:size], fields[1] == "blob", nil
}

type revFS map[string][]byte

func (f revFS) Open(name string) (fs.File, error) {
	data, err := f.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return &revFile{Reader: bytes.NewReader(data), name: path.Base(name), size: int64(len(data))}, nil
}

func (f revFS) ReadFile(name string) ([]byte, error) {
	data, ok := f[name]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return bytes.Clone(data), nil
}

type revFile struct {
	*bytes.Reader
	name string
	size int64
}

func (r *revFile) Stat() (fs.FileInfo, error) { return r, nil }
func (r *revFile) Close() error               { return nil }
func (r *revFile) Name() string               { return r.name }
func (r *revFile) Size() int64                { return r.size }
func (r *revFile) Mode() fs.FileMode          { return 0o444 }
func (r *revFile) ModTime() time.Time         { return time.Time{} }
func (r *revFile) IsDir() bool                { return false }
func (r *revFile) Sys() any                   { return nil }
