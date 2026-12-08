package daemon

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
	"github.com/versatile-sh/shinsoku/store/fs"
)

const (
	recordSchema = 2
	maxRecords   = 32
	posSuffix    = ".pos"
)

// Stamp is the stat of one file a replay depends on; a missing file has Exists false.
type Stamp struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
	Dev    uint64 `json:"dev,omitempty"`
	Ino    uint64 `json:"ino,omitempty"`
	Size   int64  `json:"size,omitempty"`
	Mtime  int64  `json:"mtime,omitempty"`
	Mode   uint32 `json:"mode,omitempty"`
}

// Record is what a served run left for its replay: the token it was read under, the files outside the tree it read,
// its output, its run record and the ledger lines it appended to the ledger file of LedgerDev and LedgerIno.
type Record struct {
	Schema     int                 `json:"schema"`
	Token      Token               `json:"token"`
	Name       string              `json:"name"`
	Suffix     string              `json:"suffix"`
	Exit       int                 `json:"exit"`
	Stdout     []byte              `json:"stdout"`
	Report     schema.Report       `json:"report"`
	Logs       map[string][]byte   `json:"logs"`
	Checks     []schema.CacheCheck `json:"checks"`
	Ledger     string              `json:"ledger"`
	LedgerDev  uint64              `json:"ledger_dev"`
	LedgerIno  uint64              `json:"ledger_ino"`
	LedgerSize int64               `json:"ledger_size"`
	Stamps     []Stamp             `json:"stamps"`
}

// Key is the digest of everything a run reads outside the tree: the binary, the folder, the arguments, the whole
// environment and which of stdin, stdout and stderr are terminals.
func Key(exe [sha256.Size]byte, dir string, args, environ []string, ttys [3]bool) string {
	h := sha256.New()
	h.Write(exe[:])
	write := func(s string) {
		_, _ = io.WriteString(h, s)
		h.Write([]byte{0})
	}
	write(dir)
	for _, a := range args {
		write("arg:" + a)
	}
	for _, e := range environ {
		write("env:" + e)
	}
	for _, t := range ttys {
		if t {
			write("tty")
		} else {
			write("pipe")
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// RecordPath is where the replay record of key is kept under root.
func RecordPath(root, key string) string {
	return filepath.Join(root, ".shinsoku", "cache", "replay", key+".json")
}

func readRecord(path string) (Record, error) {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return Record{}, err
	}
	var r Record
	if err := json.Unmarshal(data, &r); err != nil {
		return Record{}, err
	}
	if r.Schema != recordSchema {
		return Record{}, errors.New("another record schema")
	}
	return r, nil
}

func writeRecord(path string, r Record, fresh bool) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if fresh {
		_ = os.Remove(path + posSuffix)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return err
		}
		prune(filepath.Dir(path), filepath.Base(path))
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func prune(dir, keep string) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) < maxRecords {
		return
	}
	type aged struct {
		name string
		at   time.Time
	}
	var all []aged
	for _, e := range entries {
		if info, err := e.Info(); err == nil && e.Name() != keep && !strings.HasSuffix(e.Name(), posSuffix) {
			all = append(all, aged{e.Name(), info.ModTime()})
		}
	}
	slices.SortFunc(all, func(a, b aged) int { return a.at.Compare(b.at) })
	for _, a := range all[:max(0, len(all)-maxRecords+1)] {
		_ = os.Remove(filepath.Join(dir, a.name))
		_ = os.Remove(filepath.Join(dir, a.name+posSuffix))
	}
}

func (r Record) fresh(path string) (int64, bool) {
	for _, s := range r.Stamps {
		if StampOf(s.Path) != s {
			return 0, false
		}
	}
	st := StampOf(r.Ledger)
	from := r.position(path)
	if !st.Exists || st.Dev != r.LedgerDev || st.Ino != r.LedgerIno || st.Size < from || !servedOnly(r.Ledger, from, st.Size) {
		return 0, false
	}
	return st.Size, true
}

func (r Record) position(path string) int64 {
	data, err := os.ReadFile(filepath.Clean(path + posSuffix))
	if err != nil {
		return r.LedgerSize
	}
	n, err := strconv.ParseInt(string(data), 10, 64)
	if err != nil || n < r.LedgerSize {
		return r.LedgerSize
	}
	return n
}

func servedOnly(ledger string, from, to int64) bool {
	if from == to {
		return true
	}
	f, err := os.Open(filepath.Clean(ledger))
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, to-from)
	if _, err := f.ReadAt(buf, from); err != nil {
		return false
	}
	if buf[len(buf)-1] != '\n' {
		return false
	}
	for line := range bytes.SplitSeq(buf[:len(buf)-1], []byte{'\n'}) {
		var c struct {
			Verdict string `json:"verdict"`
		}
		if json.Unmarshal(line, &c) != nil || c.Verdict != schema.CacheServed {
			return false
		}
	}
	return true
}

func (r Record) replay(path, root string, end int64, clock port.Clock, stdout io.Writer) (int, error) {
	now := clock()
	store := fs.Store{Root: filepath.Join(root, ".shinsoku", "runs")}
	dir, err := store.Create(now.UTC().Format("20060102T150405Z") + r.Suffix)
	if err != nil {
		return 0, err
	}
	for rel, data := range r.Logs {
		if !filepath.IsLocal(rel) {
			return 0, fmt.Errorf("log path %q", rel)
		}
		if err := store.WriteFile(dir, rel, data); err != nil {
			return 0, err
		}
	}
	report := r.Report
	report.Name, report.Start = dir.Name, now.UTC()
	report.WallMS = clock().Sub(now).Milliseconds()
	if err := store.Save(dir, report); err != nil {
		return 0, err
	}
	var lines []byte
	for _, c := range r.Checks {
		c.Run, c.Time = dir.Name, now.UTC()
		line, err := json.Marshal(c)
		if err != nil {
			return 0, err
		}
		lines = append(append(lines, line...), '\n')
	}
	own, err := appendLedger(r.Ledger, end, lines)
	if err != nil {
		return 0, err
	}
	if own {
		_ = os.WriteFile(path+posSuffix, strconv.AppendInt(nil, end+int64(len(lines)), 10), 0o600)
	} else {
		_ = os.Remove(path)
		_ = os.Remove(path + posSuffix)
	}
	_, err = stdout.Write(bytes.ReplaceAll(r.Stdout, []byte(r.Name), []byte(dir.Name)))
	return r.Exit, err
}

func appendLedger(path string, from int64, lines []byte) (bool, error) {
	f, err := os.OpenFile(filepath.Clean(path), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return false, err
	}
	if _, err := f.Write(lines); err != nil {
		_ = f.Close()
		return false, err
	}
	if err := f.Close(); err != nil {
		return false, err
	}
	r, err := os.Open(filepath.Clean(path))
	if err != nil {
		return false, nil
	}
	defer r.Close()
	got := make([]byte, len(lines)+1)
	n, err := r.ReadAt(got, from)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, nil
	}
	return n == len(lines) && bytes.Equal(got[:n], lines), nil
}
