package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

const exitNotFound = 127

type prefixer interface {
	Prefix(ctx context.Context, dir string) (string, error)
}

type stepRunner struct {
	env       Env
	executor  port.Executor
	dir       port.RunDir
	keepTmp   bool
	gitMu     sync.Mutex
	mu        sync.Mutex
	worktrees map[string]string
	prefix    string
	cache     *resultCache
	tty       *os.File
	ttyHeld   bool
	tui       bool
	inputs    map[string]*os.File
}

func newStepRunner(env Env, executor port.Executor, dir port.RunDir) *stepRunner {
	return &stepRunner{env: env, executor: executor, dir: dir, worktrees: map[string]string{}}
}

func (r *stepRunner) log(id string) string {
	return filepath.Join(r.dir.Path, "steps", fileID(id)+".log")
}

func fileID(id string) string {
	return strings.ReplaceAll(id, "/", "%2F")
}

func projectKey(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	sum := sha256.Sum256([]byte(abs))
	return filepath.Base(abs) + "-" + hex.EncodeToString(sum[:6])
}

func (r *stepRunner) scratch(root, kind, id string) string {
	return filepath.Join(root, "shinsoku", kind, projectKey(r.env.Dir), r.dir.Name, fileID(id))
}

func (r *stepRunner) tmpDir(id string) string {
	return r.scratch(r.env.temp(), "tmp", id)
}

func (r *stepRunner) treePath(id string) string {
	return r.scratch(r.env.cache(), "worktrees", id)
}

func (r *stepRunner) addTree(ctx context.Context, id string) (string, error) {
	tree := r.treePath(id)
	if err := os.MkdirAll(filepath.Dir(tree), 0o755); err != nil {
		return "", err
	}
	r.gitMu.Lock()
	defer r.gitMu.Unlock()
	return tree, r.env.Registry.Repo.AddWorktree(ctx, r.env.Dir, tree)
}

func (r *stepRunner) inTree(tree string) string {
	return filepath.Join(tree, r.prefix)
}

func projectPrefix(ctx context.Context, env Env) string {
	p, ok := env.Registry.Repo.(prefixer)
	if !ok {
		return ""
	}
	prefix, err := p.Prefix(ctx, env.Dir)
	if err != nil {
		return ""
	}
	return prefix
}

func (r *stepRunner) removeTree(ctx context.Context, tree string) error {
	r.gitMu.Lock()
	defer r.gitMu.Unlock()
	return r.env.Registry.Repo.RemoveWorktree(ctx, r.env.Dir, tree)
}

func (r *stepRunner) run(ctx context.Context, step port.Step) port.Outcome {
	inv := port.Invocation{Step: step, Dir: filepath.Join(r.env.Dir, step.Dir), Log: r.log(step.ID), TmpDir: r.tmpDir(step.ID)}
	if out, ok := r.fromCache(ctx, step, inv); ok {
		return out
	}
	inv.Env = r.taskEnv(step.ID)
	if step.Interactive && r.claimTerminal() {
		defer r.releaseTerminal()
		inv.Stdin = r.tty
	}
	if step.Interactive && r.tui {
		in, done, err := r.openInput(step.ID)
		if err != nil {
			return port.Outcome{Status: schema.StatusFailed, Reason: "open the input of an interactive task: " + err.Error(), ExitCode: schema.NoExit}
		}
		defer done()
		inv.Stdin = in
	}
	return r.execute(ctx, step, inv)
}

func (r *stepRunner) openInput(id string) (*os.File, func(), error) {
	read, write, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	r.mu.Lock()
	if r.inputs == nil {
		r.inputs = map[string]*os.File{}
	}
	r.inputs[id] = write
	r.mu.Unlock()
	return read, func() {
		r.mu.Lock()
		delete(r.inputs, id)
		r.mu.Unlock()
		_ = write.Close()
		_ = read.Close()
	}, nil
}

func (r *stepRunner) input(id string) io.Writer {
	r.mu.Lock()
	defer r.mu.Unlock()
	if w, ok := r.inputs[id]; ok {
		return w
	}
	return nil
}

func (r *stepRunner) taskEnv(id string) map[string]string {
	env := map[string]string{"TURBO_IS_TUI": strconv.FormatBool(r.tui)}
	if key := r.cache.keyOf(id); key != "" {
		env["TURBO_HASH"] = key
	}
	return env
}

func (r *stepRunner) claimTerminal() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tty == nil || r.ttyHeld {
		return false
	}
	r.ttyHeld = true
	return true
}

func (r *stepRunner) releaseTerminal() {
	r.mu.Lock()
	r.ttyHeld = false
	r.mu.Unlock()
}

func (r *stepRunner) execute(ctx context.Context, step port.Step, inv port.Invocation) port.Outcome {
	r.cache.markWritten()
	var tree string
	if step.Isolate == port.IsolateWorktree {
		var err error
		if tree, err = r.addTree(ctx, step.ID); err != nil {
			reason := fmt.Sprintf("create worktree: %v", err)
			r.note(inv.Log, reason)
			return port.Outcome{Status: schema.StatusFailed, ExitCode: schema.NoExit, Reason: reason}
		}
		inv.Dir = filepath.Join(r.inTree(tree), step.Dir)
	}
	out := r.executor.Execute(ctx, inv)
	if tree != "" && out.ExitCode == exitNotFound {
		hint := "exit 127 (command not found) in an isolated worktree, a clean checkout of HEAD: a file made by a need or an untracked file is not there (fix: commit it, or drop isolate)"
		out.Reason += "; " + hint
		r.note(inv.Log, hint)
	}
	if !r.keepTmp {
		_ = os.RemoveAll(inv.TmpDir)
	}
	if tree != "" {
		r.release(context.WithoutCancel(ctx), step.ID, tree, out.Status, inv.Log)
	}
	r.toCache(ctx, step, inv, out)
	return out
}

func (r *stepRunner) release(ctx context.Context, id, tree string, status schema.Status, log string) {
	if status == schema.StatusFailed || status == schema.StatusTimedOut {
		r.mu.Lock()
		r.worktrees[id] = tree
		r.mu.Unlock()
		r.note(log, "worktree kept for inspection at "+tree+" (remove it with git worktree remove)")
		return
	}
	if err := r.removeTree(ctx, tree); err != nil {
		r.note(log, fmt.Sprintf("remove worktree: %v", err))
	}
}

func (r *stepRunner) note(log, msg string) {
	f, err := os.OpenFile(log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "shinsoku: %s\n", msg)
}

func (r *stepRunner) finish(steps []schema.StepRun) {
	for _, kind := range []string{"tmp", "worktrees"} {
		root := r.env.temp()
		if kind == "worktrees" {
			root = r.env.cache()
		}
		run := filepath.Dir(r.scratch(root, kind, "x"))
		_ = os.Remove(run)
		_ = os.Remove(filepath.Dir(run))
	}
	for i := range steps {
		id := steps[i].ID
		if _, err := os.Stat(r.log(id)); err == nil {
			steps[i].Log = filepath.ToSlash(filepath.Join("steps", fileID(id)+".log"))
		}
		if tree, ok := r.worktrees[id]; ok {
			steps[i].Worktree = tree
		}
	}
}

func ids(g port.Gate) []string {
	out := make([]string, len(g.Steps))
	for i, s := range g.Steps {
		out[i] = s.ID
	}
	return out
}
