package app

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/core/sched"
	"github.com/versatile-sh/shinsoku/core/tui"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/tui/term"
)

func (env Env) lookup(key string) (string, bool) {
	for i := len(env.Environ) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(env.Environ[i], "="); ok && k == key {
			return v, true
		}
	}
	return "", false
}

func useColor(env Env) bool {
	noColor, _ := env.lookup("NO_COLOR")
	on, _ := term.Color("auto", noColor != "", env.Terminal != nil)
	return on
}

func chooseUI(env Env, o runOptions, cfg port.Config, stderr io.Writer) string {
	asked := o.ui
	if asked == "" {
		asked = cfg.UI
	}
	explicit := o.ui != "" && !o.uiFromEnv
	if asked == "" {
		asked = term.UITUI
	}
	termName, _ := env.lookup("TERM")
	_, ci := env.lookup("CI")
	ui, notice, err := term.Choose(term.Request{UI: asked, StdinTTY: env.Terminal != nil, StdoutTTY: env.Terminal != nil, Term: termName, CI: ci, JSON: o.asJSON})
	if err != nil {
		return term.UIStream
	}
	if notice != "" && explicit {
		fmt.Fprintln(stderr, notice)
	}
	return ui
}

func (l *lockedWriter) swap(w io.Writer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.w = w
}

func runInTerminal(ctx context.Context, env Env, s sched.Scheduler, g port.Gate, opts sched.Options, tee sched.Observer, live *lockedWriter, after io.Writer, cfg term.Config) sched.Result {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	ticker := time.NewTicker(time.Second / term.MaxFrameRate)
	defer ticker.Stop()
	cfg.In, cfg.Out, cfg.Console = env.Terminal, env.Terminal, term.TTY{Fd: env.Terminal.Fd()}
	cfg.Now, cfg.Tick, cfg.Resize, cfg.Cancel = env.Now, ticker.C, term.NotifyResize(runCtx), cancel
	for _, step := range g.Steps {
		cfg.Steps = append(cfg.Steps, tui.Planned{ID: step.ID, Interactive: step.Interactive})
	}
	prog := term.New(cfg)
	live.swap(prog)
	s.Observer = prog
	if tee != nil {
		s.Observer = observers{prog, tee}
	}
	done := make(chan sched.Result, 1)
	go func() {
		res := s.Execute(runCtx, g, opts)
		prog.Ended(res.Status, res.Wall)
		done <- res
	}()
	uiErr := prog.Run(ctx)
	if uiErr != nil {
		cancel()
	}
	res := <-done
	live.swap(after)
	_ = prog.Replay(after)
	if uiErr != nil {
		fmt.Fprintf(after, "shinsoku: the interactive interface stopped: %v; the run was cancelled\n", uiErr)
	}
	return res
}
