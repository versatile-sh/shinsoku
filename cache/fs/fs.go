// Package fs is the port.Cache on the local disk: one JSON file per key, <root>/<first two hex digits>/<key>.json, written
// through a temporary file and a rename so a reader never sees half an entry.
package fs

import (
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
)

// Name is the name the store is registered under: cache.store in the configuration, the default.
const Name = "fs"

func hexKey(key string) bool {
	if len(key) < 16 || len(key) > 128 {
		return false
	}
	for i := range len(key) {
		if c := key[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// Cache implements port.Cache under Root, normally <user cache>/shinsoku/results/<project>.
type Cache struct {
	Root string
}

// Path is the file that holds the entry of key.
func (c Cache) Path(key string) (string, error) {
	return c.path(key)
}

func (c Cache) path(key string) (string, error) {
	if !hexKey(key) {
		return "", fmt.Errorf("cache key %q is not a hex digest: %w", key, port.ErrInvalid)
	}
	return filepath.Join(c.Root, key[:2], key+".json"), nil
}

// Get reads the entry of key; a file that does not decode, or holds another key, is an error wrapping port.ErrCorrupt.
func (c Cache) Get(key string) (port.CacheEntry, bool, error) {
	path, err := c.path(key)
	if err != nil {
		return port.CacheEntry{}, false, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, iofs.ErrNotExist) {
		return port.CacheEntry{}, false, nil
	}
	if err != nil {
		return port.CacheEntry{}, false, fmt.Errorf("read cache entry: %w", err)
	}
	var e port.CacheEntry
	if err := json.Unmarshal(data, &e); err != nil {
		return port.CacheEntry{}, false, fmt.Errorf("%s: %w: %w", path, port.ErrCorrupt, err)
	}
	if e.Key != key {
		return port.CacheEntry{}, false, fmt.Errorf("%s holds the key %q: %w", path, e.Key, port.ErrCorrupt)
	}
	return e, true, nil
}

// Put writes e under key through a temporary file in the same folder and a rename, so concurrent writers never mix entries.
func (c Cache) Put(key string, e port.CacheEntry) error {
	path, err := c.path(key)
	if err != nil {
		return err
	}
	e.Key = key
	data, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("encode cache entry: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("create cache folder: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), key+".*.tmp")
	if err != nil {
		return fmt.Errorf("write cache entry: %w", err)
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr, os.Rename(tmp.Name(), path)); err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("write cache entry: %w", err)
	}
	return nil
}

// Delete removes the entry of key and reports whether it was there.
func (c Cache) Delete(key string) (bool, error) {
	path, err := c.path(key)
	if err != nil {
		return false, err
	}
	err = os.Remove(path)
	switch {
	case errors.Is(err, iofs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("delete cache entry: %w", err)
	}
	return true, nil
}

// List returns every entry with its step and size, sorted by key; an entry it cannot read is listed with no step.
func (c Cache) List() ([]port.CacheItem, error) {
	var out []port.CacheItem
	err := filepath.WalkDir(c.Root, func(path string, d iofs.DirEntry, err error) error {
		if errors.Is(err, iofs.ErrNotExist) && path == c.Root {
			return filepath.SkipDir
		}
		if err != nil {
			return err
		}
		key, ok := strings.CutSuffix(d.Name(), ".json")
		if d.IsDir() || !ok || !hexKey(key) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		item := port.CacheItem{Key: key, Bytes: info.Size()}
		if e, found, err := c.Get(key); err == nil && found {
			item.Step = e.Step
		}
		out = append(out, item)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list cache: %w", err)
	}
	slices.SortFunc(out, func(a, b port.CacheItem) int { return strings.Compare(a.Key, b.Key) })
	return out, nil
}
