package app

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/port"
)

const keptComponents = 8

type componentStore struct{ root string }

func (env Env) components() componentStore {
	return componentStore{root: filepath.Join(env.Dir, stateDir, "cache", "components")}
}

func (s componentStore) dir(gate, step string) string {
	sum := sha256.Sum256([]byte(gate + "\x00" + step))
	return filepath.Join(s.root, hex.EncodeToString(sum[:8]))
}

func (s componentStore) put(c cache.Components) error {
	dir := s.dir(c.Gate, c.Step)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".components-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, c.Key+".json")); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	s.prune(dir)
	return nil
}

func (s componentStore) prune(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type aged struct {
		name string
		at   int64
	}
	var files []aged
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		if info, err := e.Info(); err == nil {
			files = append(files, aged{e.Name(), info.ModTime().UnixNano()})
		}
	}
	if len(files) <= keptComponents {
		return
	}
	slices.SortFunc(files, func(a, b aged) int { return cmp.Compare(b.at, a.at) })
	for _, f := range files[keptComponents:] {
		_ = os.Remove(filepath.Join(dir, f.name))
	}
}

func (s componentStore) list(gate, step string) ([]cache.Components, error) {
	dir := s.dir(gate, step)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, iofs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []cache.Components
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := iofs.ReadFile(os.DirFS(dir), e.Name())
		if err != nil {
			return nil, err
		}
		var c cache.Components
		if json.Unmarshal(data, &c) != nil || c.Version != cache.ComponentsVersion || c.Gate != gate || c.Step != step {
			continue
		}
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b cache.Components) int { return b.Time.Compare(a.Time) })
	return out, nil
}

func (s componentStore) clear(gate, step string) error {
	if step == "" {
		return os.RemoveAll(s.root)
	}
	return os.RemoveAll(s.dir(gate, step))
}

func goKeyFlags(s port.Step) string {
	if s.Go == nil {
		return ""
	}
	return fmt.Sprintf("%s\x00%s", strings.Join(s.Go.Packages, "\x00"), s.Go.Flags)
}
