package app

import (
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/versatile-sh/shinsoku/artifact"
	"github.com/versatile-sh/shinsoku/cache/remote"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

const logBlob = remote.LogBlob

const logKeep = 4 << 20

func blobName(i int) string { return remote.BlobName(i) }

func (rc *resultCache) artifacts() (port.Artifacts, bool) {
	a, ok := rc.store.(port.Artifacts)
	return a, ok
}

func (rc *resultCache) stage(def port.Step, pt *part, log, token string) ([]port.OutputFile, bool, error) {
	a, ok := rc.artifacts()
	if !ok {
		return nil, false, nil
	}
	var found []artifact.Found
	if len(def.Outputs) > 0 {
		var err error
		if found, err = artifact.Find(rc.env.Dir, def.Outputs); err != nil {
			return nil, false, err
		}
		if err := artifact.Unwritten(found, pt.before); err != nil {
			return nil, false, err
		}
	}
	blobs := []port.Blob{{Name: logBlob, Path: log, Tail: logKeep}}
	for i, f := range found {
		blobs = append(blobs, port.Blob{Name: blobName(i), Path: f.Abs})
	}
	digests, err := a.Stage(pt.key, token, blobs)
	if err != nil {
		return nil, false, err
	}
	files := make([]port.OutputFile, len(found))
	for i, f := range found {
		files[i] = port.OutputFile{Path: f.Path, Digest: digests[i+1], Mode: f.Mode}
	}
	return files, true, nil
}

func (rc *resultCache) publish(id string, e port.CacheEntry) error {
	token, staged := rc.staged[id]
	delete(rc.staged, id)
	if a, ok := rc.artifacts(); ok && staged {
		if err := a.Commit(e.Key, token); err != nil {
			a.Drop(e.Key, token)
			return err
		}
	}
	return rc.store.Put(e.Key, e)
}

func (rc *resultCache) dropStaged() {
	a, ok := rc.artifacts()
	if !ok {
		return
	}
	for id, token := range rc.staged {
		if e, found := rc.puts[id]; found {
			a.Drop(e.Key, token)
		}
	}
	rc.staged = map[string]string{}
}

func (rc *resultCache) restore(def port.Step, pt *part) error {
	if len(def.Outputs) == 0 {
		return nil
	}
	a, ok := rc.artifacts()
	if !ok || !pt.entry.Restores {
		return errors.New("the entry holds no files")
	}
	open := func(i int) (io.ReadCloser, error) { return a.Open(pt.key, blobName(i)) }
	dg := func(abs string, info iofs.FileInfo, compute func() (string, error)) (string, error) {
		return rc.verified().Cached(abs, info, rc.began, compute)
	}
	if artifact.MatchesWith(rc.env.Dir, def.Outputs, pt.entry.Files, open, dg) {
		return nil
	}
	rc.markWritten()
	return artifact.Restore(rc.env.Dir, def.Outputs, pt.entry.Files, open)
}

func (rc *resultCache) markWritten() {
	if rc == nil {
		return
	}
	rc.written.Store(true)
}

func (rc *resultCache) replay(pt *part, dst string) error {
	head := fmt.Sprintf("shinsoku: served from the cache: key %s, run %s, commit %s; nothing ran\n", pt.key, pt.entry.Run, pt.entry.Commit)
	if a, ok := rc.artifacts(); ok && pt.entry.HasLog {
		if in, err := a.Open(pt.key, logBlob); err == nil {
			defer in.Close()
			out, err := os.OpenFile(filepath.Clean(dst), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
			if err != nil {
				return err
			}
			_, werr := io.WriteString(out, head+"shinsoku: the log of that run follows\n")
			_, cerr := io.Copy(out, in)
			return errors.Join(werr, cerr, out.Close())
		}
	}
	text := head
	if len(pt.entry.LogTail) > 0 {
		text += "shinsoku: the end of that run's log:\n" + strings.Join(pt.entry.LogTail, "\n") + "\n"
	}
	return os.WriteFile(dst, []byte(text), 0o600)
}

func (rc *resultCache) plannedServed(id string) bool {
	return rc != nil && rc.pre.decisions[id].Decision == schema.CacheServed
}

func (rc *resultCache) servedNow(id string) bool {
	if rc == nil {
		return false
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	pt := rc.parts[id]
	return pt != nil && pt.served
}

func (rc *resultCache) keyOf(id string) string {
	if rc == nil {
		return ""
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if pt, ok := rc.parts[id]; ok {
		return pt.key
	}
	return rc.pre.keyed[id].Key
}

func (rc *resultCache) snapshot(def port.Step, pt *part) {
	if len(def.Outputs) == 0 {
		return
	}
	if found, err := artifact.Find(rc.env.Dir, def.Outputs); err == nil {
		pt.before = artifact.Snapshot(found)
	}
}
