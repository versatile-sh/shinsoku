package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"time"

	"github.com/versatile-sh/shinsoku/cache/remote"
	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/port"
)

func (env Env) first(names ...string) string {
	for _, n := range names {
		if v, ok := env.lookup(n); ok && v != "" {
			return v
		}
	}
	return ""
}

func (o runOptions) withRemote(env Env, rc *port.RemoteCache, stderr io.Writer) runOptions {
	if rc == nil {
		rc = &port.RemoteCache{}
	}
	link, err := readLink(env)
	if err != nil {
		fmt.Fprintf(stderr, "shinsoku: %v, so the repository link is ignored\n", err)
	}
	if !o.explicit["cache"] && !o.explicit["remote-only"] {
		switch {
		case rc.Enabled != nil && !*rc.Enabled:
			o.sources.Remote = cache.Access{}
		case link.API != "" && (o.sources.Local.Read || o.sources.Local.Write):
			o.sources.Remote = cache.Access{Read: true, Write: !o.env.readOnly}
		}
	}
	if !o.sources.Remote.Read && !o.sources.Remote.Write {
		return o
	}
	off := func(why string) runOptions {
		fmt.Fprintf(stderr, "shinsoku: %s, so --cache remote is ignored\n", why)
		o.sources.Remote = cache.Access{}
		return o
	}
	api := cmp.Or(o.api, env.first("SHINSOKU_API", "TURBO_API"), link.API, rc.APIURL)
	if api == "" {
		return off("no remote cache is configured (fix: set --api or SHINSOKU_API, or shinsoku link)")
	}
	c := &remote.Client{API: api, Token: o.token, Timeout: cmp.Or(o.remoteWait, rc.Timeout), UploadTimeout: cmp.Or(o.env.uploadWait, rc.UploadTimeout), Preflight: o.preflight}
	if !o.explicit["preflight"] && rc.Preflight != nil {
		c.Preflight = *rc.Preflight
	}
	c.Team = cmp.Or(o.team, env.first("SHINSOKU_TEAM", "TURBO_TEAM", "TURBO_TEAMID"), link.Team, rc.TeamID, rc.TeamSlug)
	if c.Token == "" {
		c.Token = env.first("SHINSOKU_TOKEN", "TURBO_TOKEN")
	}
	if c.Token == "" {
		if c.Token, err = env.storedToken(api); err != nil {
			fmt.Fprintf(stderr, "shinsoku: %v, so the stored token is not used\n", err)
		}
	}
	signature := o.signature || (!o.explicit["signature"] && rc.Signature != nil && *rc.Signature)
	if signature {
		key := env.first("SHINSOKU_REMOTE_CACHE_SIGNATURE_KEY", "TURBO_REMOTE_CACHE_SIGNATURE_KEY")
		if key == "" {
			return off("signing is on but no signature key is set (fix: set SHINSOKU_REMOTE_CACHE_SIGNATURE_KEY)")
		}
		c.SignKey = []byte(key)
	}
	o.remote = c
	return o
}

func cacheServeCmd(ctx context.Context, env Env, args []string, stdout io.Writer) error {
	c := command{name: "cache serve", summary: "Serve a remote cache over the Turborepo HTTP API.", options: []option{
		{[]string{"dir"}, "<path>", "where the artifacts are kept (required)"},
		{[]string{"addr"}, "<host:port>", "address to listen on (default 127.0.0.1:8080); a non-loopback address needs a token"},
		{[]string{"token"}, "<token>", "require this Bearer token (or SHINSOKU_TOKEN, TURBO_TOKEN); without one the server is open to loopback hosts only"},
		{[]string{"max-upload"}, "<size>", "refuse an artifact larger than this (default 1gb)"},
		{[]string{"max-store"}, "<size>", "refuse an upload that would take the stored artifacts past this (default: no bound)"},
	}}
	fs := flagSet(c)
	dir := fs.String("dir", "", "")
	addr := fs.String("addr", "127.0.0.1:8080", "")
	token := fs.String("token", "", "")
	maxUpload := fs.String("max-upload", "", "")
	maxStore := fs.String("max-store", "", "")
	positional, err := parseArgs(c, fs, args)
	if err != nil {
		return err
	}
	if len(positional) > 0 || *dir == "" {
		return badUsage("cache serve needs --dir <path> and takes no arguments (see shinsoku cache serve --help)")
	}
	var limits [2]int64
	for i, v := range []string{*maxUpload, *maxStore} {
		if v == "" {
			continue
		}
		if limits[i], err = cache.ParseSize(v); err != nil || limits[i] <= 0 {
			return badUsage(fmt.Sprintf("cache serve --max-upload and --max-store take a size such as 512mb or 10gb, not %q", v))
		}
	}
	if *token == "" {
		*token = env.first("SHINSOKU_TOKEN", "TURBO_TOKEN")
	}
	if *token == "" && !loopback(*addr) {
		return badUsage(fmt.Sprintf("cache serve --addr %s is not a loopback address and no token is set (fix: add --token <token> or SHINSOKU_TOKEN, or listen on 127.0.0.1)", *addr))
	}
	root := *dir
	if !filepath.IsAbs(root) {
		root = filepath.Join(env.Dir, root)
	}
	store := remote.Server{Dir: root, Token: *token, MaxUpload: limits[0], MaxStore: limits[1]}
	if err := store.Prepare(); err != nil {
		return err
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", *addr)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: store, ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintf(stdout, "shinsoku: serving the remote cache of %s on http://%s\n", root, ln.Addr())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	shut, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shut); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	return remote.LoopbackHost(host)
}
