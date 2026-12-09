package app

import (
	"bufio"
	"context"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

type stdinExecutor struct {
	ready chan struct{}
	got   chan string
}

func (e stdinExecutor) Execute(_ context.Context, inv port.Invocation) port.Outcome {
	if inv.Stdin == nil {
		e.got <- "no stdin"
		return port.Outcome{Status: schema.StatusFailed}
	}
	e.ready <- struct{}{}
	line, _ := bufio.NewReader(inv.Stdin).ReadString('\n')
	e.got <- line
	return port.Outcome{Status: schema.StatusPassed}
}

func TestTheViewWritesToTheStdinOfAnInteractiveTaskAndClosesIt(t *testing.T) {
	exec := stdinExecutor{ready: make(chan struct{}, 1), got: make(chan string, 1)}
	r := newStepRunner(Env{Dir: t.TempDir(), Temp: t.TempDir()}, exec, port.RunDir{Path: t.TempDir()})
	r.tui, r.keepTmp = true, true
	done := make(chan port.Outcome, 1)
	go func() { done <- r.run(t.Context(), port.Step{ID: "dev", Interactive: true, Persistent: true}) }()
	select {
	case <-exec.ready:
	case got := <-exec.got:
		t.Fatalf("the task read %q", got)
	case <-time.After(10 * time.Second):
		t.Fatal("the task never started")
	}
	if r.input("lint") != nil {
		t.Fatal("a task that is not running has an input")
	}
	if _, err := r.input("dev").Write([]byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	if got := <-exec.got; got != "hello\n" {
		t.Fatalf("the task read %q", got)
	}
	if out := <-done; out.Status != schema.StatusPassed {
		t.Fatalf("outcome %+v", out)
	}
	if r.input("dev") != nil {
		t.Fatal("the input outlived the task")
	}
}
