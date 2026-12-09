package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/port"
)

func envOf(vars ...string) lookupFunc {
	return Env{Environ: vars}.lookup
}

func TestEachVariableSetsItsOption(t *testing.T) {
	cases := map[string]struct {
		vars []string
		ok   func(o runOptions) bool
	}{
		"force":            {[]string{"TURBO_FORCE=true"}, func(o runOptions) bool { return o.force }},
		"force 1":          {[]string{"TURBO_FORCE=1"}, func(o runOptions) bool { return o.force }},
		"force false":      {[]string{"TURBO_FORCE=false"}, func(o runOptions) bool { return !o.force }},
		"cache":            {[]string{"TURBO_CACHE=local:r"}, func(o runOptions) bool { return o.sources == cache.Sources{Local: cache.Access{Read: true}} }},
		"remote only":      {[]string{"TURBO_REMOTE_ONLY=true"}, func(o runOptions) bool { return o.cache == "local:,remote:rw" && len(o.notices) == 0 }},
		"cache over only":  {[]string{"TURBO_CACHE=local:w", "TURBO_REMOTE_ONLY=true"}, func(o runOptions) bool { return o.cache == "local:w" }},
		"read only":        {[]string{"TURBO_CACHE=remote:rw", "TURBO_REMOTE_CACHE_READ_ONLY=1"}, func(o runOptions) bool { return o.sources.Remote == cache.Access{Read: true} }},
		"cache dir":        {[]string{"TURBO_CACHE_DIR=c"}, func(o runOptions) bool { return o.cacheDir == "c" }},
		"max age":          {[]string{"TURBO_CACHE_MAX_AGE=2w"}, func(o runOptions) bool { return o.env.maxAge == 14*24*time.Hour }},
		"max size":         {[]string{"TURBO_CACHE_MAX_SIZE=10GB"}, func(o runOptions) bool { return o.env.maxSize == 10<<30 }},
		"env mode":         {[]string{"TURBO_ENV_MODE=strict"}, func(o runOptions) bool { return o.envMode == envStrict }},
		"concurrency":      {[]string{"TURBO_CONCURRENCY=3"}, func(o runOptions) bool { return o.jobs == 3 && o.jobsFlag }},
		"concurrency %":    {[]string{"TURBO_CONCURRENCY=25%"}, func(o runOptions) bool { return o.jobs == 2 }},
		"ui true":          {[]string{"TURBO_UI=true"}, func(o runOptions) bool { return o.ui == "tui" && o.uiFromEnv }},
		"ui 0":             {[]string{"TURBO_UI=0"}, func(o runOptions) bool { return o.ui == "stream" && o.uiFromEnv }},
		"run summary":      {[]string{"TURBO_RUN_SUMMARY=true"}, func(o runOptions) bool { return o.summarize }},
		"log file path":    {[]string{"TURBO_LOG_FILE=out/run.json"}, func(o runOptions) bool { return o.env.logFile == "out/run.json" && !o.summarize }},
		"log file true":    {[]string{"TURBO_LOG_FILE=true"}, func(o runOptions) bool { return o.env.logFile == "" && o.summarize }},
		"timeout":          {[]string{"TURBO_REMOTE_CACHE_TIMEOUT=7"}, func(o runOptions) bool { return o.remoteWait == 7*time.Second }},
		"upload timeout":   {[]string{"TURBO_REMOTE_CACHE_UPLOAD_TIMEOUT=90"}, func(o runOptions) bool { return o.env.uploadWait == 90*time.Second }},
		"preflight":        {[]string{"TURBO_PREFLIGHT=1"}, func(o runOptions) bool { return o.preflight }},
		"empty is unset":   {[]string{"TURBO_CONCURRENCY=", "TURBO_FORCE="}, func(o runOptions) bool { return o.jobs == 4 && !o.jobsFlag && !o.force }},
		"ignored switches": {[]string{"TURBO_PRINT_VERSION_DISABLED=1", "TURBO_NO_UPDATE_NOTIFIER=1"}, func(o runOptions) bool { return len(o.notices) == 0 }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			o, err := parseRunEnv(nil, 8, envOf(c.vars...))
			if err != nil {
				t.Fatal(err)
			}
			if !c.ok(o) {
				t.Fatalf("%v gave %+v", c.vars, o)
			}
		})
	}
}

func TestAFlagWinsOverItsVariable(t *testing.T) {
	cases := map[string]struct {
		args []string
		vars []string
		ok   func(o runOptions) bool
	}{
		"concurrency":    {[]string{"--concurrency=2"}, []string{"TURBO_CONCURRENCY=6"}, func(o runOptions) bool { return o.jobs == 2 }},
		"jobs":           {[]string{"--jobs=2"}, []string{"TURBO_CONCURRENCY=6"}, func(o runOptions) bool { return o.jobs == 2 }},
		"cache":          {[]string{"--cache=local:w"}, []string{"TURBO_CACHE=local:r", "TURBO_REMOTE_ONLY=1"}, func(o runOptions) bool { return o.cache == "local:w" }},
		"remote-only":    {[]string{"--remote-only"}, []string{"TURBO_CACHE=local:r"}, func(o runOptions) bool { return o.cache == "local:,remote:rw" }},
		"read only":      {[]string{"--cache=remote:rw"}, []string{"TURBO_REMOTE_CACHE_READ_ONLY=1"}, func(o runOptions) bool { return o.sources.Remote.Write }},
		"env mode":       {[]string{"--env-mode=loose"}, []string{"TURBO_ENV_MODE=strict"}, func(o runOptions) bool { return o.envMode == envLoose }},
		"ui":             {[]string{"--ui=stream"}, []string{"TURBO_UI=true"}, func(o runOptions) bool { return o.ui == "stream" && !o.uiFromEnv }},
		"cache dir":      {[]string{"--cache-dir=f"}, []string{"TURBO_CACHE_DIR=v"}, func(o runOptions) bool { return o.cacheDir == "f" }},
		"remote timeout": {[]string{"--remote-timeout=3s"}, []string{"TURBO_REMOTE_CACHE_TIMEOUT=9"}, func(o runOptions) bool { return o.remoteWait == 3*time.Second }},
		"seconds":        {[]string{"--remote-cache-timeout=4"}, []string{"TURBO_REMOTE_CACHE_TIMEOUT=9"}, func(o runOptions) bool { return o.remoteWait == 4*time.Second }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			o, err := parseRunEnv(c.args, 8, envOf(c.vars...))
			if err != nil {
				t.Fatal(err)
			}
			if !c.ok(o) {
				t.Fatalf("%v with %v gave %+v", c.args, c.vars, o)
			}
		})
	}
}

func TestABadVariableIsAUsageErrorThatNamesIt(t *testing.T) {
	for _, v := range []string{
		"TURBO_FORCE=yes", "TURBO_CACHE=local:x", "TURBO_REMOTE_ONLY=maybe", "TURBO_ENV_MODE=tight", "TURBO_CONCURRENCY=0",
		"TURBO_CONCURRENCY=x%", "TURBO_UI=web", "TURBO_RUN_SUMMARY=on", "TURBO_REMOTE_CACHE_TIMEOUT=0", "TURBO_PREFLIGHT=2",
		"TURBO_REMOTE_CACHE_READ_ONLY=yes", "TURBO_REMOTE_CACHE_UPLOAD_TIMEOUT=-1", "TURBO_CACHE_MAX_AGE=soon", "TURBO_CACHE_MAX_SIZE=big",
	} {
		t.Run(v, func(t *testing.T) {
			_, err := parseRunEnv(nil, 8, envOf(v))
			name, value, _ := strings.Cut(v, "=")
			var u usageError
			if !errors.As(err, &u) || !strings.Contains(err.Error(), name+`="`+value+`"`) {
				t.Fatalf("err = %v, want a usage error naming %s", err, v)
			}
		})
	}
}

func TestAVariableThatAFlagOverridesIsNotChecked(t *testing.T) {
	if _, err := parseRunEnv([]string{"--concurrency=2"}, 8, envOf("TURBO_CONCURRENCY=0")); err != nil {
		t.Fatalf("the flag wins, so the variable is never read: %v", err)
	}
}

func TestTheCacheLimitVariablesWinOverTheFile(t *testing.T) {
	g := port.Gate{Cache: &port.CacheConfig{MaxAge: time.Hour, MaxSize: 100}}
	o, err := parseRunEnv(nil, 8, envOf("TURBO_CACHE_MAX_AGE=7d", "TURBO_CACHE_MAX_SIZE=500MB"))
	if err != nil {
		t.Fatal(err)
	}
	spec := newCacheSpec(g, o)
	if spec.cfg.MaxAge != 7*24*time.Hour || spec.cfg.MaxSize != 500<<20 {
		t.Fatalf("got %v %d", spec.cfg.MaxAge, spec.cfg.MaxSize)
	}
	if plain := newCacheSpec(g, runOptions{sources: cache.DefaultSources}); plain.cfg.MaxAge != time.Hour || plain.cfg.MaxSize != 100 {
		t.Fatalf("without the variables the file sets them: %v %d", plain.cfg.MaxAge, plain.cfg.MaxSize)
	}
}

func TestTheTeamIDVariableIsTheLastTeamFallback(t *testing.T) {
	o := runOptions{sources: cache.Sources{Remote: cache.Access{Read: true}}, preflight: true, env: envRest{uploadWait: time.Minute}}
	env := Env{Environ: []string{"TURBO_API=https://cache.test", "TURBO_TEAMID=team_x"}, Config: t.TempDir(), Dir: t.TempDir()}
	c := o.withRemote(env, nil, &strings.Builder{}).remote
	if c == nil || c.Team != "team_x" || !c.Preflight || c.UploadTimeout != time.Minute {
		t.Fatalf("client %+v", c)
	}
	env.Environ = append(env.Environ, "TURBO_TEAM=slug")
	if c := o.withRemote(env, nil, &strings.Builder{}).remote; c.Team != "slug" {
		t.Fatalf("TURBO_TEAM comes first: %q", c.Team)
	}
}

func TestAVariableUIFallsBackWithoutTheWarningTheFlagPrints(t *testing.T) {
	var flagOut, envOut strings.Builder
	chooseUI(Env{}, runOptions{ui: "tui"}, port.Config{}, &flagOut)
	if got := chooseUI(Env{}, runOptions{ui: "tui", uiFromEnv: true}, port.Config{}, &envOut); got != "stream" {
		t.Fatalf("ui = %q", got)
	}
	if flagOut.Len() == 0 || envOut.Len() != 0 {
		t.Fatalf("flag warning %q, variable warning %q", flagOut.String(), envOut.String())
	}
}
