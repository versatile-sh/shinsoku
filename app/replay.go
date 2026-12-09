package app

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	cachefs "github.com/versatile-sh/shinsoku/cache/fs"
	"github.com/versatile-sh/shinsoku/daemon"
	"github.com/versatile-sh/shinsoku/gitrepo"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
	"github.com/versatile-sh/shinsoku/tui/term"
)

type recording struct {
	session *daemon.Session
	out     bytes.Buffer
	errOut  bytes.Buffer
	from    int64
	outside []daemon.Stamp
}

func startRecording(env Env, o runOptions) *recording {
	if !env.Session.Quiet() || o.dry != "" || o.graph || o.asJSON || o.logOn || o.cwd != "" || env.Dir != env.Session.Root() {
		return nil
	}
	files, ok := gitrepo.Outside(env.Dir, env.Environ)
	if !ok {
		return nil
	}
	r := &recording{session: env.Session, from: daemon.StampOf(env.cacheLedger().Path).Size}
	for _, f := range files {
		r.outside = append(r.outside, daemon.StampOf(f))
	}
	return r
}

func (r *recording) tee(stdout, stderr io.Writer) (io.Writer, io.Writer) {
	if r == nil {
		return stdout, stderr
	}
	return io.MultiWriter(stdout, &r.out), io.MultiWriter(stderr, &r.errOut)
}

func (r *recording) keep(env Env, spec runSpec, report schema.Report, dir port.RunDir) {
	if r == nil || r.errOut.Len() > 0 || !replayable(spec, report) {
		return
	}
	ledger := env.cacheLedger().Path
	before := daemon.StampOf(ledger)
	checks, end, ok := ownChecks(ledger, r.from, report.Name)
	if after := daemon.StampOf(ledger); !ok || !after.Exists || after.Dev != before.Dev || after.Ino != before.Ino {
		return
	}
	rec := daemon.Record{
		Name: report.Name, Suffix: runName(time.Unix(0, 0), cmp.Or(report.Git.Head, "nocommit"), report.Mode, spec.label)[len("20060102T150405Z"):],
		Exit: ExitOK, Stdout: slices.Clone(r.out.Bytes()), Report: report, Logs: map[string][]byte{}, Checks: checks,
		Ledger: ledger, LedgerDev: before.Dev, LedgerIno: before.Ino, LedgerSize: end, Stamps: slices.Clone(r.outside),
	}
	entries := cachefs.Cache{Root: env.cacheRoot(spec.cache.cfg)}
	for _, s := range report.Steps {
		data, err := os.ReadFile(filepath.Join(dir.Path, s.Log))
		if err != nil || !filepath.IsLocal(s.Log) {
			return
		}
		rec.Logs[s.Log] = data
		path, err := entries.Path(s.Cache.Key)
		if err != nil {
			return
		}
		rec.Stamps = append(rec.Stamps, daemon.StampOf(path))
	}
	r.session.Keep(rec)
}

func replayable(spec runSpec, report schema.Report) bool {
	g := spec.gate
	c := spec.cache
	switch {
	case spec.ui != term.UIStream || c == nil || !c.mode.Read || (c.cfg.Store != "" && c.cfg.Store != cachefs.Name):
		return false
	case len(c.full.Tools) > 0 || usesIsolation(g) || slices.ContainsFunc(c.full.Steps, usesGo):
		return false
	case report.Status != schema.StatusCached || report.Git == nil || report.Git.Tree == "" || report.Git.TreeError != "" || report.Git.EndTree != report.Git.Tree:
		return false
	case len(report.Steps) == 0:
		return false
	}
	for _, s := range report.Steps {
		if s.Status != schema.StatusCached || s.Cache == nil || s.Cache.Decision != schema.CacheServed || s.Log == "" {
			return false
		}
	}
	return true
}

func ownChecks(path string, from int64, run string) ([]schema.CacheCheck, int64, bool) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, 0, false
	}
	defer f.Close()
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return nil, 0, false
	}
	var checks []schema.CacheCheck
	end := from
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var c schema.CacheCheck
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil || c.Run != run || c.Verdict != schema.CacheServed {
			return nil, 0, false
		}
		checks = append(checks, c)
		end += int64(len(sc.Bytes())) + 1
	}
	if sc.Err() != nil || len(checks) == 0 {
		return nil, 0, false
	}
	if st := daemon.StampOf(path); !st.Exists || st.Size != end {
		return nil, 0, false
	}
	return checks, end, true
}
