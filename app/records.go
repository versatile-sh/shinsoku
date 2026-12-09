package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/versatile-sh/shinsoku/core/sched"
	"github.com/versatile-sh/shinsoku/core/tui"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

const (
	recordSource = "turbo"
	levelInfo    = "info"
	levelWarn    = "warn"
	levelError   = "error"
	levelStdout  = "stdout"
	logsDir      = "logs"
)

type logRecord struct {
	Timestamp int64  `json:"timestamp"`
	Source    string `json:"source"`
	Level     string `json:"level"`
	Text      string `json:"text"`
}

type recordLog struct {
	mu     sync.Mutex
	now    func() time.Time
	ndjson io.Writer
	file   *os.File
	end    int64
	count  int
	err    error
}

func (env Env) logFilePath(name string) (string, error) {
	if name == "" {
		name = filepath.Join(stateDir, logsDir, env.Now().UTC().Format("20060102T150405.000Z")+".json")
	}
	rel := name
	if filepath.IsAbs(name) {
		var err error
		if rel, err = filepath.Rel(env.Dir, filepath.Clean(name)); err != nil {
			rel = name
		}
	}
	rel = filepath.Clean(rel)
	if !filepath.IsLocal(rel) {
		return "", badUsage(fmt.Sprintf("--log-file %s is outside the project %s (fix: a path under it, such as %s)", name, env.Dir, filepath.Join(stateDir, logsDir, "run.json")))
	}
	return rel, nil
}

func openRecordLog(env Env, ndjson io.Writer, name string, on bool) (*recordLog, error) {
	l := &recordLog{now: env.Now, ndjson: ndjson}
	if !on {
		return l, nil
	}
	rel, err := env.logFilePath(name)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(env.Dir)
	if err != nil {
		return nil, fmt.Errorf("--log-file: %w", err)
	}
	defer root.Close()
	if dir := filepath.Dir(rel); dir != "." {
		if err := root.MkdirAll(dir, 0o750); err != nil {
			return nil, badUsage(fmt.Sprintf("--log-file %s: %v", name, err))
		}
	}
	f, err := root.OpenFile(rel, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, badUsage(fmt.Sprintf("--log-file %s: %v", name, err))
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("--log-file: %w", err)
	}
	if _, err := f.WriteString("[\n]"); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("--log-file: %w", err)
	}
	l.file, l.end = f, 2
	return l, nil
}

func (l *recordLog) add(source, level, text string) {
	if l == nil {
		return
	}
	text = strings.TrimSuffix(tui.Strip(text), "\r")
	data, err := json.Marshal(logRecord{Timestamp: l.now().UnixMilli(), Source: source, Level: level, Text: text})
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ndjson != nil {
		_, _ = l.ndjson.Write(append(data, '\n'))
	}
	if l.file == nil || l.err != nil {
		return
	}
	var b bytes.Buffer
	if l.count > 0 {
		b.WriteString(",\n")
	}
	b.Write(data)
	b.WriteString("\n]")
	if _, err := l.file.WriteAt(b.Bytes(), l.end); err != nil {
		l.err = err
		return
	}
	l.end += int64(b.Len()) - 1
	l.count++
}

func (l *recordLog) close() error {
	if l == nil || l.file == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	err := l.file.Close()
	l.file = nil
	if l.err != nil {
		return fmt.Errorf("--log-file: %w", l.err)
	}
	return err
}

type recordWriter struct {
	log     *recordLog
	level   string
	echo    io.Writer
	mu      sync.Mutex
	partial []byte
}

func (w *recordWriter) Write(p []byte) (int, error) {
	if w.echo != nil {
		if _, err := w.echo.Write(p); err != nil {
			return 0, err
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	rest := append(w.partial, p...)
	for {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			break
		}
		w.log.add(recordSource, w.level, string(rest[:i]))
		rest = rest[i+1:]
	}
	w.partial = bytes.Clone(rest)
	return len(p), nil
}

func (w *recordWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.partial) > 0 {
		w.log.add(recordSource, w.level, string(w.partial))
		w.partial = nil
	}
}

func plainOf(w io.Writer) io.Writer {
	if r, ok := w.(*recordWriter); ok {
		if r.echo == nil {
			return io.Discard
		}
		return r.echo
	}
	return w
}

type outputObserver struct{ out *taskOutput }

func (o outputObserver) Started(s port.Step) { o.out.start(s.ID) }

func (o outputObserver) Finished(r schema.StepRun) { o.out.finish(r.ID, true) }

type observers []sched.Observer

func (all observers) Started(s port.Step) {
	for _, o := range all {
		o.Started(s)
	}
}

func (all observers) Finished(r schema.StepRun) {
	for _, o := range all {
		o.Finished(r)
	}
}
