package fs

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/schema"
)

const (
	foldSchema = 1
	foldTail   = 256
	foldEvery  = 16 << 10
)

type foldFile struct {
	Schema int         `json:"schema"`
	Offset int64       `json:"offset"`
	Tail   string      `json:"tail"`
	Fold   *cache.Fold `json:"fold"`
}

// Fold returns the standings folded from every check: the fold kept beside the ledger plus the lines after it. A kept fold
// that does not match the ledger's bytes is ignored, and it is renewed once enough lines follow it.
func (l CacheLedger) Fold() (*cache.Fold, error) {
	f, err := os.Open(filepath.Clean(l.Path))
	if errors.Is(err, iofs.ErrNotExist) {
		return cache.NewFold(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("read ledger: %w", err)
	}
	defer f.Close()
	kept, ok := l.keptFold(f)
	if !ok {
		kept = foldFile{Fold: cache.NewFold()}
	}
	if _, err := f.Seek(kept.Offset, io.SeekStart); err != nil {
		return nil, fmt.Errorf("read ledger: %w", err)
	}
	rest, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("read ledger: %w", err)
	}
	checks, err := parseLines[schema.CacheCheck](rest)
	if err != nil {
		if kept.Offset > 0 {
			return l.foldAll()
		}
		return nil, fmt.Errorf("%s %w", l.Path, err)
	}
	for _, c := range checks {
		kept.Fold.Add(c)
	}
	if complete := bytes.LastIndexByte(rest, '\n') + 1; complete == len(rest) && complete >= foldEvery {
		l.keepFold(f, kept.Fold, kept.Offset+int64(complete))
	}
	return kept.Fold, nil
}

func (l CacheLedger) foldAll() (*cache.Fold, error) {
	checks, err := l.Load()
	if err != nil {
		return nil, err
	}
	fold := cache.NewFold()
	for _, c := range checks {
		fold.Add(c)
	}
	return fold, nil
}

func (l CacheLedger) foldPath() string {
	return l.Path + ".fold"
}

func (l CacheLedger) keptFold(ledger *os.File) (foldFile, bool) {
	data, err := os.ReadFile(filepath.Clean(l.foldPath()))
	if err != nil {
		return foldFile{}, false
	}
	var kept foldFile
	if json.Unmarshal(data, &kept) != nil || kept.Schema != foldSchema || kept.Fold == nil || kept.Fold.Gates == nil || kept.Offset <= 0 {
		return foldFile{}, false
	}
	tail, ok := tailOf(ledger, kept.Offset)
	if !ok || tail != kept.Tail {
		return foldFile{}, false
	}
	return kept, true
}

func (l CacheLedger) keepFold(ledger *os.File, fold *cache.Fold, offset int64) {
	tail, ok := tailOf(ledger, offset)
	if !ok {
		return
	}
	data, err := json.Marshal(foldFile{Schema: foldSchema, Offset: offset, Tail: tail, Fold: fold})
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(l.Path), ".fold-*")
	if err != nil {
		return
	}
	_, werr := tmp.Write(data)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), l.foldPath())
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
	}
}

func tailOf(ledger *os.File, offset int64) (string, bool) {
	from := max(offset-foldTail, 0)
	buf := make([]byte, offset-from)
	if _, err := ledger.ReadAt(buf, from); err != nil || buf[len(buf)-1] != '\n' {
		return "", false
	}
	sum := sha256.Sum256(strconv.AppendInt(buf, offset, 10))
	return hex.EncodeToString(sum[:]), true
}
