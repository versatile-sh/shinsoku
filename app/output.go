package app

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/versatile-sh/shinsoku/tui/term"
)

const (
	orderAuto    = "auto"
	orderStream  = "stream"
	orderGrouped = "grouped"
	prefixAuto   = "auto"
	prefixTask   = "task"
	prefixNone   = "none"
)

const (
	outputPoll = 25 * time.Millisecond
	partialCap = 64 << 10
	replayRead = 32 << 10
)

type taskOutput struct {
	w        *lockedWriter
	grouped  bool
	prefixed bool
	log      func(id string) string
	rec      *recordLog
	mu       sync.Mutex
	follow   *term.Follower
	followed map[string]bool
	partial  map[string][]byte
	stop     chan struct{}
	done     chan struct{}
}

func newTaskOutput(w *lockedWriter, order string, prefixed bool, log func(id string) string) *taskOutput {
	if order != orderStream && order != orderGrouped {
		return nil
	}
	return &taskOutput{w: w, grouped: order == orderGrouped, prefixed: prefixed, log: log, followed: map[string]bool{}, partial: map[string][]byte{}}
}

func (o *taskOutput) start(id string) {
	if o == nil || o.grouped {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.follow == nil {
		o.follow = term.NewFollower()
		o.stop, o.done = make(chan struct{}), make(chan struct{})
		go o.poll()
	}
	o.follow.Add(id, o.log(id))
	o.followed[id] = true
}

func (o *taskOutput) poll() {
	t := time.NewTicker(outputPoll)
	defer t.Stop()
	defer close(o.done)
	for {
		select {
		case <-o.stop:
			return
		case <-t.C:
			o.mu.Lock()
			o.w.hold(func(w io.Writer) { o.emitAll(w, o.follow.Poll()) })
			o.mu.Unlock()
		}
	}
}

func (o *taskOutput) finish(id string, show bool) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.followed[id] {
		delete(o.followed, id)
		o.follow.Finish(id, o.log(id))
		o.w.hold(func(w io.Writer) {
			for o.follow.Following(id) {
				o.emitAll(w, o.follow.Poll())
			}
			o.flush(w, id)
		})
		return
	}
	if show {
		o.w.hold(func(w io.Writer) { o.replay(w, id) })
	}
}

func (o *taskOutput) close() {
	if o == nil {
		return
	}
	o.mu.Lock()
	started := o.follow != nil
	o.mu.Unlock()
	if !started {
		return
	}
	close(o.stop)
	<-o.done
	o.mu.Lock()
	defer o.mu.Unlock()
	o.w.hold(func(w io.Writer) {
		o.emitAll(w, o.follow.Poll())
		for id := range o.partial {
			o.flush(w, id)
		}
	})
	o.follow.Close()
}

func (o *taskOutput) replay(w io.Writer, id string) {
	f, err := os.Open(filepath.Clean(o.log(id)))
	if err != nil {
		return
	}
	defer f.Close()
	buf := make([]byte, replayRead)
	for {
		n, err := f.Read(buf)
		o.emit(w, id, buf[:n])
		if err != nil {
			break
		}
	}
	o.flush(w, id)
}

func (o *taskOutput) emitAll(w io.Writer, chunks []term.Chunk) {
	for _, c := range chunks {
		o.emit(w, c.ID, c.Data)
	}
}

func (o *taskOutput) emit(w io.Writer, id string, data []byte) {
	if len(data) == 0 {
		return
	}
	prefix := o.prefix(id)
	var out bytes.Buffer
	rest := data
	if held, ok := o.partial[id]; ok {
		rest = append(held, data...)
	}
	for {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			break
		}
		out.WriteString(prefix)
		out.Write(rest[:i+1])
		o.rec.add(id, levelStdout, string(rest[:i]))
		rest = rest[i+1:]
	}
	if len(rest) >= partialCap {
		out.WriteString(prefix)
		out.Write(rest)
		out.WriteByte('\n')
		o.rec.add(id, levelStdout, string(rest))
		rest = nil
	}
	o.partial[id] = bytes.Clone(rest)
	if len(rest) == 0 {
		delete(o.partial, id)
	}
	_, _ = plainOf(w).Write(out.Bytes())
}

func (o *taskOutput) flush(w io.Writer, id string) {
	rest, ok := o.partial[id]
	if !ok {
		return
	}
	delete(o.partial, id)
	o.rec.add(id, levelStdout, string(rest))
	_, _ = io.WriteString(plainOf(w), o.prefix(id)+string(rest)+"\n")
}

func (o *taskOutput) prefix(id string) string {
	if !o.prefixed {
		return ""
	}
	if pkg, task, ok := strings.Cut(id, "#"); ok {
		return pkg + ":" + task + ": "
	}
	return id + ": "
}

func (l *lockedWriter) hold(f func(w io.Writer)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f(l.w)
}

func (env Env) logOrder(flag string) (string, error) {
	order := flag
	if order == "" {
		order, _ = env.lookup("TURBO_LOG_ORDER")
		if order != "" && order != orderAuto && order != orderStream && order != orderGrouped {
			return "", badUsage(fmt.Sprintf("TURBO_LOG_ORDER=%q: use stream, grouped or auto", order))
		}
	}
	if order == orderAuto || order == "" {
		if _, ci := env.lookup("CI"); ci {
			return orderGrouped, nil
		}
		return orderStream, nil
	}
	return order, nil
}
