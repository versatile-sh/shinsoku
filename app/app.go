// Package app is the composition root of the shinsoku command line: flags, the registry of adapters and the exit-code contract.
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/versatile-sh/shinsoku/daemon"
	"github.com/versatile-sh/shinsoku/gitrepo"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/tui/term"
	"github.com/versatile-sh/shinsoku/version"
)

// Version is the shinsoku version written into every report.
const Version = version.Number

// Exit codes: every step passed or runs agree; a step failed or runs differ; a usage or configuration error. A failed
// run exits with the highest exit code of its failed steps instead of ExitFail when that code is above 1.
const (
	ExitOK    = 0
	ExitFail  = 1
	ExitUsage = 2
)

// Env is everything shinsoku reads from the process; tests build their own. Temp, Cache, Config: scratch, cache, login
// folders (empty: the user's); Stdin: what login reads; Terminal: the --ui=tui terminal or nil; Self: the shinsoku command.
type Env struct {
	Now           port.Clock
	Dir           string
	Environ       []string
	CPUs          int
	Registry      Registry
	Temp          string
	Cache         string
	Config        string
	Stdin         io.Reader
	Terminal      *os.File
	Session       *daemon.Session
	SinglePackage bool
	Self          []string
	Verbosity     int
}

func (env Env) temp() string {
	if env.Temp != "" {
		return env.Temp
	}
	return os.TempDir()
}

func (env Env) cache() string {
	if env.Cache != "" {
		return env.Cache
	}
	if dir, err := os.UserCacheDir(); err == nil {
		return dir
	}
	return env.temp()
}

// Main runs shinsoku with the real process environment and returns the exit code.
func Main(args []string, stdout, stderr io.Writer) int {
	return MainWith(args, stdout, stderr, nil)
}

// MainWith is Main for a run that already asked the daemon for its token; session may be nil.
func MainWith(args []string, stdout, stderr io.Writer, session *daemon.Session) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(stderr, "shinsoku:", err)
		return ExitUsage
	}
	env := Env{Now: time.Now, Dir: dir, Environ: os.Environ(), CPUs: runtime.NumCPU(), Session: session, Stdin: os.Stdin}
	if term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()) {
		env.Terminal = os.Stdin
	}
	env.Registry = DefaultRegistry(env.Environ)
	env.Registry.Repo = gitrepo.Repo{Now: env.Now, Environ: env.Environ}
	return Run(ctx, env, args, stdout, stderr)
}

// Run dispatches one command line and returns the exit code.
func Run(ctx context.Context, env Env, args []string, stdout, stderr io.Writer) int {
	args, level, err := verbosityOf(args)
	if err != nil {
		return exitCode(err, stderr)
	}
	env.Verbosity = max(env.Verbosity, level)
	if len(args) == 0 {
		fmt.Fprintln(stdout, usageText())
		return ExitOK
	}
	switch args[0] {
	case "init":
		err = initCmd(ctx, env, args[1:], stdout, stderr)
	case "run":
		err = runCmd(ctx, env, args[1:], stdout, stderr)
	case "ls":
		err = lsCmd(ctx, env, args[1:], stdout, stderr)
	case "query":
		err = queryCmd(ctx, env, args[1:], stdout, stderr)
	case "boundaries":
		err = boundariesCmd(ctx, env, args[1:], stdout, stderr)
	case "graph":
		err = graphCmd(ctx, env, args[1:], stdout, stderr)
	case "watch":
		err = watchCmd(ctx, env, args[1:], stdout, stderr)
	case "prune":
		err = pruneCmd(ctx, env, args[1:], stdout, stderr)
	case "cache":
		err = cacheCmd(ctx, env, args[1:], stdout, stderr)
	case "login":
		err = loginCmd(ctx, env, args[1:], stdout, stderr)
	case "logout":
		err = logoutCmd(env, args[1:], stdout)
	case "link":
		err = linkCmd(env, args[1:], stdout, stderr)
	case "unlink":
		err = unlinkCmd(env, args[1:], stdout)
	case "gen":
		err = genCmd(ctx, env, args[1:], stdout, stderr)
	case "microfrontends":
		err = microfrontendsCmd(env, args[1:], stdout, stderr)
	case "daemon":
		err = daemonCmd(ctx, env, args[1:], stdout, stderr)
	case "report":
		err = reportCmd(env, args[1:], stdout, stderr)
	case "explain":
		err = explainCmd(ctx, env, args[1:], stdout, stderr)
	case "config":
		err = configCmd(env, args[1:], stdout)
	case "schema":
		err = schemaCmd(args[1:], stdout)
	case "info":
		err = infoCmd(env, args[1:], stdout)
	case "bin":
		err = binCmd(args[1:], stdout)
	case "docs":
		err = docsCmd(args[1:], stdout)
	case "version", "--version":
		fmt.Fprintln(stdout, "shinsoku", Version)
	case "help", "-h", "--help":
		err = helpCmd(args[1:], stdout)
	default:
		err = shorthandCmd(ctx, env, args, stdout, stderr)
	}
	var h helpError
	if errors.As(err, &h) {
		fmt.Fprint(stdout, h.Error())
		return ExitOK
	}
	return exitCode(err, stderr)
}

func helpCmd(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		fmt.Fprintln(stdout, usageText())
		return nil
	}
	c, ok := findCommand(args[0])
	if !ok {
		return badUsage(fmt.Sprintf("unknown command %q", args[0]))
	}
	return helpError{c}
}

var errFailed = errors.New("failed")

type usageError struct {
	msg  string
	task string
}

func (e usageError) Error() string { return e.msg }

func badUsage(msg string) error { return usageError{msg: msg} }

func shorthandCmd(ctx context.Context, env Env, args []string, stdout, stderr io.Writer) error {
	err := runCmd(ctx, env, args, stdout, stderr)
	var u usageError
	if errors.As(err, &u) && u.task == args[0] {
		names := make([]string, len(commands))
		for i, c := range commands {
			names[i] = c.name
		}
		return badUsage(fmt.Sprintf("%q is not a command (%s), and %s", u.task, strings.Join(names, ", "), u.msg))
	}
	return err
}

func exitCode(err error, stderr io.Writer) int {
	var (
		u      usageError
		failed taskExitError
	)
	switch {
	case err == nil:
		return ExitOK
	case errors.As(err, &failed):
		return failed.code
	case errors.Is(err, errFailed):
		return ExitFail
	case errors.Is(err, errConfigInvalid):
		return ExitUsage
	case errors.Is(err, flag.ErrHelp):
		return ExitUsage
	case errors.As(err, &u):
		fmt.Fprintf(stderr, "shinsoku: %s\n(see shinsoku --help)\n", u.msg)
		return ExitUsage
	default:
		fmt.Fprintln(stderr, "shinsoku:", err)
		return ExitUsage
	}
}

func parseFlagsRest(fs *flag.FlagSet, args []string) (positional, rest []string, err error) {
	for {
		if err := fs.Parse(args); err != nil {
			return nil, nil, err
		}
		left := fs.Args()
		if n := len(args) - len(left); n > 0 && args[n-1] == "--" {
			return positional, left, nil
		}
		if len(left) == 0 {
			return positional, nil, nil
		}
		positional = append(positional, left[0])
		args = left[1:]
	}
}

func parseFlags(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return positional, nil
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}
