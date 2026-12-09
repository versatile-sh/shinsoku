package app

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/cache/remote"
)

const (
	playgroundAddr    = "127.0.0.1:0"
	playgroundMaxBody = 1 << 20
	playgroundPath    = "/graphql"
)

const playgroundPage = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>shinsoku query</title>
<style>
body { font: 14px system-ui, sans-serif; margin: 1rem; display: grid; gap: .5rem; grid-template-columns: 1fr 1fr; }
textarea, pre { font: 13px ui-monospace, monospace; width: 100%; box-sizing: border-box; }
textarea { height: 14rem; }
pre { grid-column: 1 / 3; background: #f4f4f4; padding: .5rem; min-height: 10rem; white-space: pre-wrap; }
label { display: grid; gap: .25rem; }
</style>
</head>
<body>
<label>Query<textarea id="query">{ packages { items { name path } } }</textarea></label>
<label>Variables (JSON)<textarea id="variables">{}</textarea></label>
<button id="run" type="button">Run</button>
<pre id="out"></pre>
<script>
document.getElementById("run").addEventListener("click", async () => {
  const out = document.getElementById("out");
  let variables;
  try { variables = JSON.parse(document.getElementById("variables").value || "{}"); }
  catch (e) { out.textContent = "variables: " + e.message; return; }
  const res = await fetch("/graphql", { method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ query: document.getElementById("query").value, variables }) });
  out.textContent = JSON.stringify(await res.json(), null, 2);
});
</script>
</body>
</html>
`

type playgroundRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

func queryPlayground(ctx context.Context, env Env, fs *flag.FlagSet, positional []string, cwd, gate, addr string, on bool, stdout io.Writer) error {
	if !on {
		return badUsage("query --addr is where --playground listens (fix: add --playground, or drop --addr)")
	}
	var other []string
	fs.Visit(func(f *flag.Flag) {
		if !slices.Contains([]string{"playground", "addr", "cwd", "gate"}, f.Name) {
			other = append(other, "--"+f.Name)
		}
	})
	if len(positional) > 0 || len(other) > 0 {
		return badUsage(fmt.Sprintf("query --playground takes --addr, --gate and --cwd, and no query or %s (the page sends the queries)", strings.Join(append(positional, other...), " ")))
	}
	env, err := env.at(cwd)
	if err != nil {
		return err
	}
	return graphQLPlayground(ctx, env, gate, addr, stdout)
}

func graphQLPlayground(ctx context.Context, env Env, gate, addr string, stdout io.Writer) error {
	if addr == "" {
		addr = playgroundAddr
	}
	bind, err := loopbackBind(ctx, addr)
	if err != nil {
		return err
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", bind)
	if err != nil {
		return err
	}
	tcp, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !tcp.IP.IsLoopback() {
		_ = ln.Close()
		return badUsage(fmt.Sprintf("query --playground --addr %s listened on %s, which is not a loopback address", addr, ln.Addr()))
	}
	srv := &http.Server{
		Handler:           playground{env: env, gate: gate, port: strconv.Itoa(tcp.Port)},
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       time.Minute,
	}
	fmt.Fprintf(stdout, "shinsoku: GraphQL playground on http://%s/ (Ctrl-C stops it)\n", ln.Addr())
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

func loopbackBind(ctx context.Context, addr string) (string, error) {
	refuse := badUsage(fmt.Sprintf("query --playground --addr %s: the playground listens on a loopback address only, such as 127.0.0.1:4000", addr))
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", refuse
	}
	if ip := net.ParseIP(host); ip != nil {
		if !ip.IsLoopback() {
			return "", refuse
		}
		return addr, nil
	}
	if !remote.LoopbackHost(host) {
		return "", refuse
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		return "", refuse
	}
	for _, ip := range ips {
		if !ip.IP.IsLoopback() {
			return "", refuse
		}
	}
	return net.JoinHostPort(ips[0].IP.String(), port), nil
}

type playground struct {
	env  Env
	gate string
	port string
}

func (p playground) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil && !strings.Contains(r.Host, ":") {
		host, port, err = r.Host, "80", nil
	}
	if err != nil || !remote.LoopbackHost(host) || port != p.port {
		http.Error(w, "the playground answers loopback hosts only", http.StatusForbidden)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	switch {
	case r.URL.Path == "/" && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'")
		_, _ = io.WriteString(w, playgroundPage)
	case r.URL.Path == playgroundPath && r.Method == http.MethodPost:
		p.query(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (p playground) query(w http.ResponseWriter, r *http.Request) {
	if kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || kind != "application/json" {
		http.Error(w, "send the query as application/json", http.StatusUnsupportedMediaType)
		return
	}
	var req playgroundRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, playgroundMaxBody)).Decode(&req); err != nil {
		http.Error(w, "the body is not a JSON object with query and variables", http.StatusBadRequest)
		return
	}
	if req.Variables == nil {
		req.Variables = map[string]any{}
	}
	resp := runGraphQL(r.Context(), &gqlExec{env: p.env, gate: p.gate, stderr: io.Discard}, req.Query, req.Variables)
	w.Header().Set("Content-Type", "application/json")
	if len(resp.Errors) > 0 {
		w.WriteHeader(http.StatusBadRequest)
	}
	_ = json.NewEncoder(w).Encode(resp)
}
