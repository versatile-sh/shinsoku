package app_test

import (
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

func TestInfoPrintsTheVersionThePlatformAndTheEnvironment(t *testing.T) {
	dir, extra := filterProject(t)
	env := newEnv(t, dir, append(extra, "CI=", "TERM=xterm-test", "TERM_PROGRAM=probe", "SHELL=/bin/probe-sh", "SHINSOKU_DAEMON=off")...)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r := cli(t, env, "info")
	for _, want := range []string{"shinsoku " + app.Version, "executable: " + exe, "daemon: off", "package manager: npm", "os: " + runtime.GOOS, "arch: " + runtime.GOARCH, "cpus: 4", "TERM: xterm-test", "TERM_PROGRAM: probe", "SHELL: /bin/probe-sh", "CI: (unset)", "stdin is a terminal: false"} {
		if r.code != app.ExitOK || !strings.Contains(r.stdout, want) {
			t.Fatalf("info lacks %q: exit %d\n%s%s", want, r.code, r.stdout, r.stderr)
		}
	}
	r = cli(t, env, "info", "--json")
	var got struct {
		Version, Executable, PackageManager string
		Daemon                              struct{ Status string }
		Platform                            struct {
			OS, Arch string
			CPUs     int
		}
		Environment struct {
			Term, TermProgram, Shell string
			StdinTerminal            bool
		}
	}
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil || r.code != app.ExitOK {
		t.Fatalf("info --json: exit %d %v\n%s", r.code, err, r.stdout)
	}
	if got.Version != app.Version || got.Executable != exe || got.PackageManager != "npm" || got.Daemon.Status != "off" || got.Platform.OS != runtime.GOOS || got.Platform.CPUs != 4 || got.Environment.Term != "xterm-test" || got.Environment.Shell != "/bin/probe-sh" || got.Environment.StdinTerminal {
		t.Fatalf("info --json: %+v", got)
	}
	if r := cli(t, newEnv(t, t.TempDir()), "info"); r.code != app.ExitOK || !strings.Contains(r.stdout, "package manager: none") {
		t.Fatalf("info outside a workspace: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if r := cli(t, env, "info", "extra"); r.code != app.ExitUsage {
		t.Fatalf("info extra: exit %d", r.code)
	}
}

func TestBinPrintsTheExecutableAndDocsTheAddress(t *testing.T) {
	env := newEnv(t, t.TempDir())
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if r := cli(t, env, "bin"); r.code != app.ExitOK || r.stdout != exe+"\n" {
		t.Fatalf("bin: exit %d %q", r.code, r.stdout)
	}
	if r := cli(t, env, "bin", "x"); r.code != app.ExitUsage {
		t.Fatalf("bin x: exit %d", r.code)
	}
	if r := cli(t, env, "docs"); r.code != app.ExitOK || r.stdout != "https://github.com/versatile-sh/shinsoku#readme\n" {
		t.Fatalf("docs: exit %d %q", r.code, r.stdout)
	}
	if r := cli(t, env, "docs", "remote", "cache"); r.code != app.ExitOK || r.stdout != "https://github.com/search?q=repo%3Aversatile-sh%2Fshinsoku+remote+cache&type=code\n" {
		t.Fatalf("docs remote cache: exit %d %q", r.code, r.stdout)
	}
	if r := cli(t, env, "help", "info"); r.code != app.ExitOK || !strings.Contains(r.stdout, "--json") {
		t.Fatalf("help info: exit %d %q", r.code, r.stdout)
	}
}

func TestAgentGuidanceKeepsOnlyItsOwnBlockOfAgentsMD(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"shinsoku.json": `{"agentGuidance": true, "tasks": {"t": {"command": "echo t"}}}`})
	git(t, dir, "init", "-q", "-b", "main")
	env := newEnv(t, dir)
	if r := cli(t, env, "run"); r.code != app.ExitOK {
		t.Fatalf("run: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	first := readFile(t, dir, "AGENTS.md")
	if !strings.HasPrefix(first, "<!-- shinsoku agent guidance: start -->\n") || !strings.HasSuffix(first, "<!-- shinsoku agent guidance: end -->\n") || !strings.Contains(first, "https://github.com/versatile-sh/shinsoku#readme") {
		t.Fatalf("a new AGENTS.md:\n%s", first)
	}
	own := "# Team notes\n\nRun the linters first.\n\n"
	stale := "<!-- shinsoku agent guidance: start -->\nold text\n<!-- shinsoku agent guidance: end -->\n"
	writeFiles(t, dir, map[string]string{"AGENTS.md": own + stale + "\n## After\n\nkept\n"})
	if r := cli(t, env, "run"); r.code != app.ExitOK {
		t.Fatalf("run: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if got := readFile(t, dir, "AGENTS.md"); got != own+first+"\n## After\n\nkept\n" {
		t.Fatalf("a refreshed AGENTS.md:\n%s", got)
	}
	broken := own + "<!-- shinsoku agent guidance: start -->\nno end\n"
	writeFiles(t, dir, map[string]string{"AGENTS.md": broken})
	if r := cli(t, env, "run"); r.code != app.ExitOK || !strings.Contains(r.stderr, "broken shinsoku block") {
		t.Fatalf("a broken block: exit %d\n%s", r.code, r.stderr)
	}
	if got := readFile(t, dir, "AGENTS.md"); got != broken {
		t.Fatalf("a broken block was rewritten:\n%s", got)
	}
	writeFiles(t, dir, map[string]string{"shinsoku.json": `{"agentGuidance": false, "tasks": {"t": {"command": "echo t"}}}`, "AGENTS.md": own})
	if r := cli(t, env, "run"); r.code != app.ExitOK || readFile(t, dir, "AGENTS.md") != own {
		t.Fatalf("agentGuidance false touched AGENTS.md: exit %d", r.code)
	}
	writeFiles(t, dir, map[string]string{"shinsoku.json": `{"agentGuidance": "yes", "tasks": {"t": {"command": "echo t"}}}`})
	if r := cli(t, env, "run"); r.code != app.ExitUsage || !strings.Contains(r.stderr, "agentGuidance must be true or false") {
		t.Fatalf("a bad agentGuidance: exit %d\n%s", r.code, r.stderr)
	}
}
