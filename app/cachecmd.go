package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/fingerprint"
	"github.com/versatile-sh/shinsoku/port"
)

func cacheCmd(ctx context.Context, env Env, args []string, stdout, stderr io.Writer) error {
	c, _ := findCommand("cache")
	if len(args) == 0 {
		return badUsage("cache takes status, clear or serve (see shinsoku cache --help)")
	}
	switch args[0] {
	case "status":
		return cacheStatusCmd(env, args[1:], stdout)
	case "clear":
		return cacheClearCmd(env, args[1:], stdout)
	case "serve":
		return cacheServeCmd(ctx, env, args[1:], stdout)
	case "-h", "--help", "-help":
		return helpError{c}
	}
	return badUsage(fmt.Sprintf("unknown cache command %q: use status, clear or serve (see shinsoku cache --help)", args[0]))
}

func cacheSub(name, summary string, options ...option) command {
	return command{name: "cache " + name, summary: summary, options: append(options, gateOption, cwdOption, cacheDirOption)}
}

func cacheGate(env Env, name, cwd, dir string, positional []string, c command) (Env, port.Gate, port.Cache, error) {
	if len(positional) > 0 {
		return env, port.Gate{}, nil, badUsage(fmt.Sprintf("%s takes no arguments (see shinsoku %s --help)", c.name, c.name))
	}
	env, err := env.at(cwd)
	if err != nil {
		return env, port.Gate{}, nil, err
	}
	cfg, err := loadConfig(env)
	if err != nil {
		return env, port.Gate{}, nil, err
	}
	g, err := pickGate(cfg, name)
	if err != nil {
		return env, port.Gate{}, nil, err
	}
	conf := port.CacheConfig{}
	if g.Cache != nil {
		conf = *g.Cache
	}
	if dir == "" {
		dir, _ = env.lookup("TURBO_CACHE_DIR")
	}
	if dir != "" {
		conf.Dir = dir
	}
	store, err := env.cacheStore(conf)
	return env, g, store, err
}

type cacheStanding struct {
	ID         string `json:"id"`
	Entries    int    `json:"entries"`
	Bytes      int64  `json:"bytes"`
	Streak     int    `json:"streak"`
	Trusted    bool   `json:"trusted"`
	Served     int    `json:"served"`
	Absent     int    `json:"absent"`
	Agreements int    `json:"agreements"`
	Misses     int    `json:"misses"`
	Flaky      int    `json:"flaky"`
	Unproven   int    `json:"unproven"`
	LastMiss   string `json:"last_miss,omitempty"`
}

func cacheStatusCmd(env Env, args []string, stdout io.Writer) error {
	c := cacheSub("status", "Per task: cached entries and their size, the cache streak and whether it is trusted, hits used, checks.",
		option{[]string{"json"}, "", "print JSON"})
	fs := flagSet(c)
	asJSON := fs.Bool("json", false, "")
	name := fs.String("gate", "", "")
	cwd := fs.String("cwd", "", "")
	dir := fs.String("cache-dir", "", "")
	positional, err := parseArgs(c, fs, args)
	if err != nil {
		return err
	}
	env, g, store, err := cacheGate(env, *name, *cwd, *dir, positional, c)
	if err != nil {
		return err
	}
	items, err := store.List()
	if err != nil {
		return err
	}
	ledger := env.cacheLedger()
	checks, err := ledger.Load()
	if err != nil {
		return err
	}
	defs := map[string]string{}
	for _, s := range g.Steps {
		defs[s.ID] = fingerprint.Definition(s)
	}
	agreements := 0
	if g.Cache != nil {
		agreements = g.Cache.Agreements
	}
	rows := map[string]*cacheStanding{}
	var order []string
	row := func(id string) *cacheStanding {
		if r, ok := rows[id]; ok {
			return r
		}
		rows[id] = &cacheStanding{ID: id}
		order = append(order, id)
		return rows[id]
	}
	for _, s := range g.Steps {
		row(s.ID)
	}
	var total int64
	for _, it := range items {
		id := it.Step
		if id == "" {
			id = "(unreadable)"
		}
		r := row(id)
		r.Entries++
		r.Bytes += it.Bytes
		total += it.Bytes
	}
	for _, s := range cache.Standings(checks, g.Name) {
		r := row(s.ID)
		if defs[s.ID] == s.Def {
			r.Streak = s.Streak
		}
		r.Served, r.Absent, r.Agreements, r.Misses, r.Flaky, r.Unproven, r.LastMiss = s.Served, s.Absent, s.Agreements, s.Misses, s.Flaky, s.Unproven, s.LastMiss
		r.Trusted = agreements > 0 && r.Streak >= agreements
	}
	out := make([]cacheStanding, 0, len(order))
	for _, id := range order {
		out = append(out, *rows[id])
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{"gate": g.Name, "agreements": agreements, "entries": len(items), "bytes": total, "ledger": shownPath(env, ledger.Path), "steps": out})
	}
	state := "caching is off (no cache section in the configuration)"
	if g.Cache != nil {
		state = fmt.Sprintf("a hit is used after %d agreements in a row", agreements)
	}
	fmt.Fprintf(stdout, "%s: %s; %d entries, %s; ledger %s\n", g.Name, state, len(items), size(total), shownPath(env, ledger.Path))
	width := len("task")
	for _, r := range out {
		width = max(width, len(r.ID))
	}
	fmt.Fprintf(stdout, "%-*s  %7s  %8s  %6s  %7s  %6s  %6s  %10s  %6s  %5s  %8s\n", width, "task", "entries", "size", "streak", "trusted", "served", "absent", "agreements", "misses", "flaky", "unproven")
	for _, r := range out {
		trusted := "no"
		if r.Trusted {
			trusted = "yes"
		}
		fmt.Fprintf(stdout, "%-*s  %7d  %8s  %6d  %7s  %6d  %6d  %10d  %6d  %5d  %8d\n", width, r.ID, r.Entries, size(r.Bytes), r.Streak, trusted, r.Served, r.Absent, r.Agreements, r.Misses, r.Flaky, r.Unproven)
	}
	for _, r := range out {
		if r.LastMiss != "" {
			fmt.Fprintf(stdout, "last miss  %s  %s\n", r.ID, r.LastMiss)
		}
	}
	return nil
}

func size(b int64) string {
	switch {
	case b >= 1<<20:
		return fmt.Sprintf("%.1fMiB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1fKiB", float64(b)/(1<<10))
	}
	return fmt.Sprintf("%dB", b)
}

func cacheClearCmd(env Env, args []string, stdout io.Writer) error {
	c := cacheSub("clear", "Delete the cached results, all of them or those of one task; the ledger keeps the streaks.",
		option{[]string{"task", "step"}, "<id>", "delete only the entries of this task"})
	fs := flagSet(c)
	var step string
	fs.StringVar(&step, "task", "", "")
	fs.StringVar(&step, "step", "", "")
	name := fs.String("gate", "", "")
	cwd := fs.String("cwd", "", "")
	dir := fs.String("cache-dir", "", "")
	positional, err := parseArgs(c, fs, args)
	if err != nil {
		return err
	}
	scoped, gate, store, err := cacheGate(env, *name, *cwd, *dir, positional, c)
	if err != nil {
		return err
	}
	items, err := store.List()
	if err != nil {
		return err
	}
	if err := scoped.components().clear(gate.Name, step); err != nil {
		return err
	}
	n := 0
	for _, it := range items {
		if step != "" && it.Step != step {
			continue
		}
		ok, err := store.Delete(it.Key)
		if err != nil {
			return err
		}
		if ok {
			n++
		}
	}
	what := "every task"
	if step != "" {
		what = "task " + step
	}
	entries := fmt.Sprintf("%d entries", n)
	if n == 1 {
		entries = "1 entry"
	}
	fmt.Fprintf(stdout, "deleted %s of %s; the ledger keeps the streaks\n", entries, what)
	return nil
}

var cacheDirOption = option{[]string{"cache-dir"}, "<dir>", "read the entries kept in <dir> instead of the default folder (or TURBO_CACHE_DIR)"}
