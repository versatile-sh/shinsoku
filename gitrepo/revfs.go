package gitrepo

import (
	"bytes"
	"context"
	"io/fs"
	"os/exec"
	"path"
	"time"
)

// FilesAt returns the files of commit rev, with names relative to dir; a name rev lacks is fs.ErrNotExist. It runs git.
func (Repo) FilesAt(ctx context.Context, dir, rev string) fs.FS {
	return revFS{git: func(args ...string) *exec.Cmd { return neutralGit(ctx, dir, args...) }, rev: rev}
}

type revFS struct {
	git func(args ...string) *exec.Cmd
	rev string
}

func (f revFS) Open(name string) (fs.File, error) {
	data, err := f.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return &revFile{Reader: bytes.NewReader(data), name: path.Base(name), size: int64(len(data))}, nil
}

func (f revFS) ReadFile(name string) ([]byte, error) {
	if !fs.ValidPath(name) || name == "." {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	object := f.rev + ":./" + name
	if err := f.git("cat-file", "-e", object).Run(); err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	data, err := f.git("cat-file", "blob", object).Output()
	if err != nil {
		return nil, &fs.PathError{Op: "read", Path: name, Err: err}
	}
	return data, nil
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
