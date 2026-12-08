package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/versatile-sh/shinsoku/daemon"
)

var daemonCommand = command{
	name: "daemon", args: "[status|stop]",
	summary: "Watch the project tree so a run whose every task is served skips the scan (opt-in, Linux).",
	about: "shinsoku daemon runs in the foreground until stopped, idle for --idle, or killed. It answers only this user on a unix\n" +
		"socket under $XDG_RUNTIME_DIR, holds paths, stats and hashes, and never a result: when it is unsure, the run scans.\n" +
		"SHINSOKU_DAEMON=off turns it off; it is off by default when CI is set (SHINSOKU_DAEMON=on turns it on).",
	options: []option{
		{[]string{"idle"}, "<duration>", "exit after this long with no run (default 30m)"},
		cwdOption,
	},
}

func daemonCmd(ctx context.Context, env Env, args []string, stdout, stderr io.Writer) error {
	fs := flagSet(daemonCommand)
	idle := fs.Duration("idle", daemon.DefaultIdle, "")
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
	root, err := filepath.EvalSymlinks(env.Dir)
	if err != nil {
		return err
	}
	sock, err := daemon.SocketPath(env.Environ, root, Version)
	if err != nil {
		return err
	}
	switch action {
	case "":
		if !daemon.Enabled(env.Environ) {
			return badUsage("the daemon is off: SHINSOKU_DAEMON=off or CI is set (SHINSOKU_DAEMON=on turns it on)")
		}
		err := daemon.Serve(ctx, daemon.Options{Root: root, Version: Version, Environ: env.Environ, Idle: *idle, Log: stderr, Now: env.Now})
		if errors.Is(err, daemon.ErrUnsupported) {
			return badUsage(err.Error())
		}
		return err
	case "status":
		st, err := daemon.Query(sock, Version)
		if err != nil {
			fmt.Fprintf(stdout, "no daemon answers for %s\n", root)
			return errFailed
		}
		fmt.Fprintf(stdout, "pid %d, %s, version %s, epoch %x, generation %d, %d folders watched, %s\n", st.PID, st.Root, st.Version, st.Epoch, st.Gen, st.Watches, st.State)
		return nil
	case "stop":
		if err := daemon.Stop(sock, Version); err != nil {
			fmt.Fprintf(stdout, "no daemon answers for %s\n", root)
			return errFailed
		}
		fmt.Fprintf(stdout, "stopped the daemon of %s\n", root)
		return nil
	}
	return badUsage(fmt.Sprintf("daemon %q: use status or stop, or no argument to start it", action))
}
