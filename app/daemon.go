package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/daemon"
	"github.com/versatile-sh/shinsoku/exec/local"
)

const (
	daemonWait     = 10 * time.Second
	daemonPoll     = 20 * time.Millisecond
	daemonLogLines = 50
)

var daemonCommand = command{
	name: "daemon", args: "[status|start|stop|restart|clean|logs]",
	summary: "Watch the project tree so a run whose every task is served skips the scan (opt-in, Linux).",
	about: "shinsoku daemon runs in the foreground until stopped, idle for --idle, or killed; daemon start runs it in the background,\n" +
		"logging to a file next to its socket (daemon logs prints its last lines, --path its path). restart stops and starts it;\n" +
		"clean stops it and removes its socket, lock, log and replay records. It answers only this user on a unix socket under\n" +
		"$XDG_RUNTIME_DIR, holds paths, stats and hashes, and never a result: when it is unsure, the run scans.\n" +
		"SHINSOKU_DAEMON=off turns it off; it is off by default when CI is set (SHINSOKU_DAEMON=on turns it on).",
	options: []option{
		{[]string{"idle"}, "<duration>", "exit after this long with no run (default 30m)"},
		{[]string{"path"}, "", "daemon logs: print the path of the log instead of its last lines"},
		cwdOption,
	},
}

type daemonPaths struct {
	root, sock, log string
}

func daemonCmd(ctx context.Context, env Env, args []string, stdout, stderr io.Writer) error {
	fs := flagSet(daemonCommand)
	idle := fs.Duration("idle", daemon.DefaultIdle, "")
	path := fs.Bool("path", false, "")
	cwd := fs.String("cwd", "", "")
	positional, err := parseArgs(daemonCommand, fs, args)
	if err != nil {
		return err
	}
	if env, err = env.at(*cwd); err != nil {
		return err
	}
	action, err := oneOptional(positional, "action")
	if err != nil {
		return err
	}
	if *path && action != "logs" {
		return badUsage("daemon --path goes with logs")
	}
	root, err := filepath.EvalSymlinks(env.Dir)
	if err != nil {
		return err
	}
	p := daemonPaths{root: root}
	if p.sock, err = daemon.SocketPath(env.Environ, root, Version); err != nil {
		return err
	}
	if p.log, err = daemon.LogPath(env.Environ, root, Version); err != nil {
		return err
	}
	switch action {
	case "":
		if !daemon.Enabled(env.Environ) {
			return daemonOff()
		}
		err := daemon.Serve(ctx, daemon.Options{Root: root, Version: Version, Environ: env.Environ, Idle: *idle, Log: stderr, Now: env.Now})
		if errors.Is(err, daemon.ErrUnsupported) {
			return badUsage(err.Error())
		}
		return err
	case "status":
		st, err := daemon.Query(p.sock, Version)
		if err != nil {
			fmt.Fprintf(stdout, "no daemon answers for %s\n", root)
			return errFailed
		}
		fmt.Fprintf(stdout, "pid %d, %s, version %s, epoch %x, generation %d, %d folders watched, %s\n", st.PID, st.Root, st.Version, st.Epoch, st.Gen, st.Watches, st.State)
		return nil
	case "stop":
		if err := daemon.Stop(p.sock, Version); err != nil {
			fmt.Fprintf(stdout, "no daemon answers for %s\n", root)
			return errFailed
		}
		fmt.Fprintf(stdout, "stopped the daemon of %s\n", root)
		return nil
	case "start":
		return daemonStart(ctx, env, p, *idle, stdout)
	case "restart":
		if err := daemonHalt(p); err != nil {
			return err
		}
		return daemonStart(ctx, env, p, *idle, stdout)
	case "clean":
		return daemonClean(p, stdout)
	case "logs":
		return daemonLogs(p.log, *path, stdout)
	}
	return badUsage(fmt.Sprintf("daemon %q: use status, start, stop, restart, clean or logs, or no argument to run it in the foreground", action))
}

func daemonOff() error {
	return badUsage("the daemon is off: SHINSOKU_DAEMON=off or CI is set (SHINSOKU_DAEMON=on turns it on)")
}

func daemonStart(ctx context.Context, env Env, p daemonPaths, idle time.Duration, stdout io.Writer) error {
	if runtime.GOOS != "linux" {
		return badUsage(daemon.ErrUnsupported.Error())
	}
	if !daemon.Enabled(env.Environ) {
		return daemonOff()
	}
	if st, err := daemon.Query(p.sock, Version); err == nil {
		fmt.Fprintf(stdout, "the daemon of %s already runs, pid %d\n", p.root, st.PID)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p.log), 0o700); err != nil {
		return err
	}
	log, err := os.OpenFile(p.log, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	self, err := env.self()
	if err != nil {
		return err
	}
	exited, err := local.Detached(ctx, env.Environ, p.root, log, self[0], append(self[1:], "daemon", "--idle", idle.String(), "--cwd", p.root)...)
	if err != nil {
		return err
	}
	for deadline := time.Now().Add(daemonWait); time.Now().Before(deadline); {
		if st, err := daemon.Query(p.sock, Version); err == nil {
			fmt.Fprintf(stdout, "started the daemon of %s, pid %d, log %s\n", p.root, st.PID, p.log)
			return nil
		}
		select {
		case <-exited:
			return fmt.Errorf("the daemon of %s exited at start (see %s)", p.root, p.log)
		case <-time.After(daemonPoll):
		}
	}
	return fmt.Errorf("the daemon of %s did not answer within %s (see %s)", p.root, daemonWait, p.log)
}

func daemonHalt(p daemonPaths) error {
	_ = daemon.Stop(p.sock, Version)
	for deadline := time.Now().Add(daemonWait); daemon.Held(p.sock); {
		if time.Now().After(deadline) {
			return fmt.Errorf("the daemon of %s still holds %s.lock after %s (end its process)", p.root, p.sock, daemonWait)
		}
		time.Sleep(daemonPoll)
	}
	return nil
}

func daemonClean(p daemonPaths, stdout io.Writer) error {
	if err := daemonHalt(p); err != nil {
		return err
	}
	var errs []error
	for _, path := range []string{p.sock, p.sock + ".lock", p.log} {
		if err := os.RemoveAll(path); err != nil {
			errs = append(errs, err)
		}
	}
	if err := removeInside(p.root, filepath.Dir(daemon.RecordPath(".", "x"))); err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "removed the daemon state of %s\n", p.root)
	return nil
}

func removeInside(dir, rel string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.RemoveAll(rel); err != nil {
		return fmt.Errorf("%s: %w (a link out of the project is never followed)", filepath.Join(dir, rel), err)
	}
	return nil
}

func daemonLogs(path string, only bool, stdout io.Writer) error {
	if only {
		fmt.Fprintln(stdout, path)
		return nil
	}
	data, err := os.ReadFile(filepath.Clean(path))
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(stdout, "no daemon log at %s (daemon start writes it)\n", path)
		return errFailed
	}
	if err != nil {
		return err
	}
	lines := strings.SplitAfter(string(bytes.TrimRight(data, "\n")), "\n")
	_, err = io.WriteString(stdout, strings.Join(lines[max(0, len(lines)-daemonLogLines):], "")+"\n")
	return err
}

func (env Env) self() ([]string, error) {
	if len(env.Self) > 0 {
		return env.Self, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return []string{exe}, nil
}
