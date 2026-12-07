package fs

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"os"
	"path/filepath"

	"github.com/versatile-sh/shinsoku/schema"
)

// Ledger keeps the shadow comparisons of a project, one JSON line each, at Path, normally .shinsoku/shadow/ledger.jsonl.
type Ledger struct {
	Path string
}

// Append adds e as one line with a single write to a file opened for appending, so concurrent writers never interleave a line.
func (l Ledger) Append(e schema.ShadowEntry) error {
	line, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("encode ledger line: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(l.Path), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(l.Path), err)
	}
	f, err := os.OpenFile(l.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open ledger: %w", err)
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		_ = f.Close()
		return fmt.Errorf("write ledger: %w", err)
	}
	return f.Close()
}

// Load returns every entry in file order, none when the ledger does not exist yet.
func (l Ledger) Load() ([]schema.ShadowEntry, error) {
	data, err := os.ReadFile(l.Path)
	if errors.Is(err, iofs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read ledger: %w", err)
	}
	var out []schema.ShadowEntry
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for n := 1; sc.Scan(); n++ {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var e schema.ShadowEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, fmt.Errorf("%s line %d: %w (fix: remove the broken line)", l.Path, n, err)
		}
		out = append(out, e)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read ledger: %w", err)
	}
	return out, nil
}
