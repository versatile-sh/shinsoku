package fs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"os"
	"path/filepath"
	"time"
)

// TimesSchema is the version of a times file.
const TimesSchema = 1

// ErrCorruptTimes is returned by Load when a times file cannot be read as one; callers plan as if none were recorded.
var ErrCorruptTimes = errors.New("corrupt times file")

// Times keeps the unit times of each split step in Root, normally .shinsoku/times, one <step id>.json per step.
type Times struct {
	Root string
}

type timesFile struct {
	Schema   int              `json:"schema"`
	Step     string           `json:"step"`
	Splitter string           `json:"splitter"`
	UnitsMS  map[string]int64 `json:"units_ms"`
}

// Load returns the recorded unit times of step, or none when nothing was recorded for its splitter.
func (t Times) Load(step, splitter string) (map[string]time.Duration, error) {
	data, err := os.ReadFile(t.path(step))
	if errors.Is(err, iofs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read times of %s: %w", step, err)
	}
	var f timesFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%w %s: %w (the next passing run writes it again)", ErrCorruptTimes, t.path(step), err)
	}
	if f.Splitter != splitter || f.Schema != TimesSchema {
		return nil, nil
	}
	out := make(map[string]time.Duration, len(f.UnitsMS))
	for k, v := range f.UnitsMS {
		out[k] = time.Duration(v) * time.Millisecond
	}
	return out, nil
}

// Merge writes the units of fresh over those already recorded for step, through a unique temporary file, and returns the file path.
func (t Times) Merge(step, splitter string, fresh map[string]time.Duration) (string, error) {
	old, err := t.Load(step, splitter)
	if err != nil {
		old = nil
	}
	f := timesFile{Schema: TimesSchema, Step: step, Splitter: splitter, UnitsMS: make(map[string]int64, len(old)+len(fresh))}
	for k, v := range old {
		f.UnitsMS[k] = v.Milliseconds()
	}
	for k, v := range fresh {
		f.UnitsMS[k] = v.Milliseconds()
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(f); err != nil {
		return "", fmt.Errorf("encode times: %w", err)
	}
	if err := os.MkdirAll(t.Root, 0o755); err != nil {
		return "", fmt.Errorf("create %s: %w", t.Root, err)
	}
	path := t.path(step)
	tmp, err := os.CreateTemp(t.Root, filepath.Base(path)+".*.tmp")
	if err != nil {
		return "", fmt.Errorf("write times: %w", err)
	}
	_, werr := tmp.Write(buf.Bytes())
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr, os.Chmod(tmp.Name(), 0o644), os.Rename(tmp.Name(), path)); err != nil {
		_ = os.Remove(tmp.Name())
		return "", fmt.Errorf("write times: %w", err)
	}
	return path, nil
}

func (t Times) path(step string) string {
	return filepath.Join(t.Root, step+".json")
}
