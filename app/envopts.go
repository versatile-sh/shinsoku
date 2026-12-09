package app

import (
	"errors"
	"flag"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/tui/term"
)

type lookupFunc func(name string) (string, bool)

func noEnv(string) (string, bool) { return "", false }

type envFlag struct {
	name   string
	target string
	wins   []string
	value  func(v string, cpus int) (string, bool, error)
}

var envFlags = []envFlag{
	{"TURBO_FORCE", "force", []string{"force"}, envSwitch},
	{"TURBO_CACHE", "cache", []string{"cache", "remote-only"}, envCache},
	{"TURBO_REMOTE_ONLY", "cache", []string{"cache", "remote-only"}, envRemoteOnly},
	{"TURBO_CACHE_DIR", "cache-dir", []string{"cache-dir"}, envText},
	{"TURBO_ENV_MODE", "env-mode", []string{"env-mode"}, envMode},
	{"TURBO_CONCURRENCY", "concurrency", []string{"concurrency", "jobs"}, envConcurrency},
	{"TURBO_UI", "ui", []string{"ui"}, envUI},
	{"TURBO_RUN_SUMMARY", "summarize", []string{"summarize"}, envSwitch},
	{"TURBO_REMOTE_CACHE_TIMEOUT", "remote-cache-timeout", []string{"remote-cache-timeout", "remote-timeout"}, envSeconds},
	{"TURBO_PREFLIGHT", "preflight", []string{"preflight"}, envSwitch},
}

func applyEnvFlags(fs *flag.FlagSet, cli map[string]bool, lookup lookupFunc, cpus int) (map[string]bool, error) {
	fromEnv := map[string]bool{}
	for _, e := range envFlags {
		v, ok := lookup(e.name)
		if !ok || v == "" || anySet(cli, e.wins) || anySet(fromEnv, e.wins) {
			continue
		}
		value, apply, err := e.value(v, cpus)
		if err != nil {
			return nil, badUsage(fmt.Sprintf("%s=%q: %v", e.name, v, err))
		}
		if !apply {
			continue
		}
		if err := fs.Set(e.target, value); err != nil {
			return nil, badUsage(fmt.Sprintf("%s=%q: %v", e.name, v, err))
		}
		fromEnv[e.target] = true
	}
	return fromEnv, nil
}

func anySet(set map[string]bool, names []string) bool {
	for _, n := range names {
		if set[n] {
			return true
		}
	}
	return false
}

func envBool(v string) (bool, error) {
	switch strings.ToLower(v) {
	case "true", "1":
		return true, nil
	case "false", "0":
		return false, nil
	}
	return false, errors.New("use true, 1, false or 0")
}

func envSwitch(v string, _ int) (string, bool, error) {
	on, err := envBool(v)
	return "true", on, err
}

func envText(v string, _ int) (string, bool, error) { return v, true, nil }

func envCache(v string, _ int) (string, bool, error) {
	if _, err := cache.ParseSources(v); err != nil {
		return "", false, err
	}
	return v, true, nil
}

func envRemoteOnly(v string, _ int) (string, bool, error) {
	on, err := envBool(v)
	return "local:,remote:rw", on, err
}

func envMode(v string, _ int) (string, bool, error) {
	if v != envLoose && v != envStrict {
		return "", false, errors.New("use loose or strict")
	}
	return v, true, nil
}

func envConcurrency(v string, cpus int) (string, bool, error) {
	if _, err := concurrency(v, cpus); err != nil {
		_, why, _ := strings.Cut(err.Error(), ": ")
		return "", false, errors.New(why)
	}
	return v, true, nil
}

func envUI(v string, _ int) (string, bool, error) {
	switch strings.ToLower(v) {
	case "true", "1", term.UITUI:
		return term.UITUI, true, nil
	case "false", "0", term.UIStream:
		return term.UIStream, true, nil
	}
	return "", false, errors.New("use true, 1, false, 0, tui or stream")
}

func envSeconds(v string, _ int) (string, bool, error) {
	if _, err := seconds(v); err != nil {
		return "", false, err
	}
	return v, true, nil
}

func seconds(v string) (time.Duration, error) {
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, errors.New("give a whole number of seconds of at least 1")
	}
	return time.Duration(n) * time.Second, nil
}

type envRest struct {
	readOnly   bool
	uploadWait time.Duration
	maxAge     time.Duration
	maxSize    int64
	logFile    string
	summarize  bool
}

func readEnvRest(lookup lookupFunc, cli map[string]bool) (envRest, error) {
	var r envRest
	get := func(name string) string {
		v, _ := lookup(name)
		return v
	}
	bad := func(name string, err error) error {
		return badUsage(fmt.Sprintf("%s=%q: %v", name, get(name), err))
	}
	var err error
	if v := get("TURBO_REMOTE_CACHE_READ_ONLY"); v != "" && !anySet(cli, []string{"cache", "remote-only"}) {
		if r.readOnly, err = envBool(v); err != nil {
			return r, bad("TURBO_REMOTE_CACHE_READ_ONLY", err)
		}
	}
	if v := get("TURBO_REMOTE_CACHE_UPLOAD_TIMEOUT"); v != "" {
		if r.uploadWait, err = seconds(v); err != nil {
			return r, bad("TURBO_REMOTE_CACHE_UPLOAD_TIMEOUT", err)
		}
	}
	if v := get("TURBO_CACHE_MAX_AGE"); v != "" {
		if r.maxAge, err = cache.ParseAge(v); err != nil {
			return r, bad("TURBO_CACHE_MAX_AGE", err)
		}
	}
	if v := get("TURBO_CACHE_MAX_SIZE"); v != "" {
		if r.maxSize, err = cache.ParseSize(v); err != nil {
			return r, bad("TURBO_CACHE_MAX_SIZE", err)
		}
	}
	if v := get("TURBO_LOG_FILE"); v != "" {
		on, err := envBool(v)
		switch {
		case err != nil:
			r.logFile = v
		case on:
			r.summarize = true
		}
	}
	return r, nil
}
