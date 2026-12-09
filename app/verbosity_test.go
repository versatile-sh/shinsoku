package app_test

import (
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

func TestDashVIsVerbosityAndOnlyVersionPrintsTheVersion(t *testing.T) {
	env := newEnv(t, t.TempDir())
	if r := cli(t, env, "--version"); r.code != app.ExitOK || strings.TrimSpace(r.stdout) != "shinsoku "+app.Version {
		t.Fatalf("--version: %d %q", r.code, r.stdout)
	}
	if r := cli(t, env, "-v"); strings.TrimSpace(r.stdout) == "shinsoku "+app.Version {
		t.Fatalf("-v printed the version: %q", r.stdout)
	}
	if r := cli(t, env, "--verbosity=4", "run"); r.code != app.ExitUsage {
		t.Fatalf("--verbosity=4: %d %s", r.code, r.stderr)
	}
}

func TestVerbosityLevelsPrintNamesAndNeverValues(t *testing.T) {
	p := envProjectWith(t, "GLOBAL_A=s3cr3t-value")
	r := cli(t, p.env, "run", "--dry=json", "-vvv")
	if r.code != app.ExitOK {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	for _, want := range []string{"shinsoku: info: 1 tasks selected", "shinsoku: debug: task t:", "shinsoku: trace: task t: inherited variables the key hashes: [GLOBAL_A]"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("-vvv lacks %q:\n%s", want, r.stderr)
		}
	}
	if strings.Contains(r.stderr, "s3cr3t-value") {
		t.Fatalf("a variable value reached stderr:\n%s", r.stderr)
	}
	if r := cli(t, p.env, "run", "--dry=json", "-v"); !strings.Contains(r.stderr, "shinsoku: info:") || strings.Contains(r.stderr, "shinsoku: debug:") {
		t.Fatalf("-v prints info only:\n%s", r.stderr)
	}
	if r := cli(t, p.env, "run", "--dry=json"); strings.Contains(r.stderr, "shinsoku: info:") {
		t.Fatalf("no -v printed info:\n%s", r.stderr)
	}
}

func TestTheInfoLineNamesTheModeTheRunResolved(t *testing.T) {
	p := envProjectWith(t)
	r := cli(t, p.env, "run", "--dry=json", "--env-mode=strict", "-v")
	if !strings.Contains(r.stderr, "env mode strict") {
		t.Fatalf("exit %d, no strict mode named:\n%s", r.code, r.stderr)
	}
	if r := cli(t, p.env, "run", "--dry=json", "--env-mode=loose", "-v"); !strings.Contains(r.stderr, "env mode loose") {
		t.Fatalf("exit %d, no loose mode named:\n%s", r.code, r.stderr)
	}
}
