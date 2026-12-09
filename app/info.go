package app

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/versatile-sh/shinsoku/daemon"
	"github.com/versatile-sh/shinsoku/tui/term"
)

const docsURL = "https://github.com/versatile-sh/shinsoku#readme"

var infoCommand = command{
	name: "info", summary: "Print the version, the executable, the daemon, the package manager, the platform and the environment.",
	options: []option{{[]string{"json"}, "", "print JSON"}, cwdOption},
}

var binCommand = command{name: "bin", summary: "Print the path of the shinsoku executable that runs."}

var docsCommand = command{
	name: "docs", args: "[words...]", summary: "Print the address of the documentation, or of a search of it for the words.",
}

type infoReport struct {
	Version        string       `json:"version"`
	Executable     string       `json:"executable"`
	Daemon         infoDaemon   `json:"daemon"`
	PackageManager string       `json:"packageManager"`
	Platform       infoPlatform `json:"platform"`
	Environment    infoEnviron  `json:"environment"`
}

type infoDaemon struct {
	Status string `json:"status"`
	PID    int    `json:"pid,omitempty"`
}

type infoPlatform struct {
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	CPUs   int    `json:"cpus"`
	Memory int64  `json:"memory"`
}

type infoEnviron struct {
	CI            string `json:"ci"`
	Term          string `json:"term"`
	TermProgram   string `json:"termProgram"`
	Shell         string `json:"shell"`
	StdinTerminal bool   `json:"stdinTerminal"`
}

func infoCmd(env Env, args []string, stdout io.Writer) error {
	fs := flagSet(infoCommand)
	asJSON := fs.Bool("json", false, "")
	cwd := fs.String("cwd", "", "")
	positional, err := parseArgs(infoCommand, fs, args)
	if err != nil {
		return err
	}
	if len(positional) > 0 {
		return badUsage(fmt.Sprintf("info takes no argument, and got %q", positional[0]))
	}
	if env, err = env.at(*cwd); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	r := infoReport{
		Version: Version, Executable: exe, Daemon: daemonInfo(env), PackageManager: "none",
		Platform:    infoPlatform{OS: runtime.GOOS, Arch: runtime.GOARCH, CPUs: env.CPUs, Memory: totalMemory()},
		Environment: infoEnviron{CI: lookupEnv(env.Environ, "CI"), Term: lookupEnv(env.Environ, "TERM"), TermProgram: lookupEnv(env.Environ, "TERM_PROGRAM"), Shell: lookupEnv(env.Environ, "SHELL"), StdinTerminal: stdinTerminal(env)},
	}
	if w, ok, err := env.Registry.Workspace.Workspace(env.Dir); err == nil && ok && w.Manager != "" {
		r.PackageManager = w.Manager
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	}
	d := r.Daemon.Status
	if r.Daemon.PID > 0 {
		d += ", pid " + strconv.Itoa(r.Daemon.PID)
	}
	mem := "unknown"
	if r.Platform.Memory > 0 {
		mem = strconv.FormatInt(r.Platform.Memory>>20, 10) + " MiB"
	}
	e := r.Environment
	fmt.Fprintf(stdout, "shinsoku %s\n  executable: %s\n  daemon: %s\n  package manager: %s\n", r.Version, r.Executable, d, r.PackageManager)
	fmt.Fprintf(stdout, "platform\n  os: %s\n  arch: %s\n  cpus: %d\n  memory: %s\n", r.Platform.OS, r.Platform.Arch, r.Platform.CPUs, mem)
	fmt.Fprintf(stdout, "environment\n  CI: %s\n  TERM: %s\n  TERM_PROGRAM: %s\n  SHELL: %s\n  stdin is a terminal: %t\n", orNone(e.CI), orNone(e.Term), orNone(e.TermProgram), orNone(e.Shell), e.StdinTerminal)
	return nil
}

func daemonInfo(env Env) infoDaemon {
	switch {
	case !daemon.Enabled(env.Environ):
		return infoDaemon{Status: "off"}
	case runtime.GOOS != "linux":
		return infoDaemon{Status: "unsupported"}
	}
	root, err := filepath.EvalSymlinks(env.Dir)
	if err != nil {
		return infoDaemon{Status: "not running"}
	}
	sock, err := daemon.SocketPath(env.Environ, root, Version)
	if err != nil {
		return infoDaemon{Status: "not running"}
	}
	st, err := daemon.Query(sock, Version)
	if err != nil {
		return infoDaemon{Status: "not running"}
	}
	return infoDaemon{Status: "running", PID: st.PID}
}

func totalMemory() int64 {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(sc.Text(), "MemTotal:"); ok {
			kib, err := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "kB")), 10, 64)
			if err != nil {
				return 0
			}
			return kib << 10
		}
	}
	return 0
}

func stdinTerminal(env Env) bool {
	f, ok := env.Stdin.(*os.File)
	return ok && term.IsTerminal(f.Fd())
}

func lookupEnv(environ []string, name string) string {
	for i := len(environ) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(environ[i], name+"="); ok {
			return v
		}
	}
	return ""
}

func orNone(s string) string {
	if s == "" {
		return "(unset)"
	}
	return s
}

func binCmd(args []string, stdout io.Writer) error {
	fs := flagSet(binCommand)
	positional, err := parseArgs(binCommand, fs, args)
	if err != nil {
		return err
	}
	if len(positional) > 0 {
		return badUsage(fmt.Sprintf("bin takes no argument, and got %q", positional[0]))
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, exe)
	return nil
}

func docsCmd(args []string, stdout io.Writer) error {
	fs := flagSet(docsCommand)
	positional, err := parseArgs(docsCommand, fs, args)
	if err != nil {
		return err
	}
	if len(positional) == 0 {
		fmt.Fprintln(stdout, docsURL)
		return nil
	}
	q := url.Values{"q": {"repo:versatile-sh/shinsoku " + strings.Join(positional, " ")}, "type": {"code"}}
	fmt.Fprintln(stdout, "https://github.com/search?"+q.Encode())
	return nil
}
