package microfrontends

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// HopHeader marks a request the proxy forwarded; one that comes back carrying it is answered 508, not forwarded again.
const HopHeader = "X-Shinsoku-Mfe-Hop"

// Handler routes each request to the application that owns its path. An application that does not answer gets a
// 502 that names it; the request never falls through to another application.
func Handler(c Config, errLog io.Writer) http.Handler {
	logger := slog.NewLogLogger(slog.NewTextHandler(errLog, nil), slog.LevelWarn)
	proxies := map[string]*httputil.ReverseProxy{}
	for _, a := range c.Apps {
		target := &url.URL{Scheme: "http", Host: a.Address}
		proxies[a.Name] = &httputil.ReverseProxy{
			Rewrite: func(r *httputil.ProxyRequest) {
				r.SetURL(target)
				r.Out.Host = r.In.Host
				r.SetXForwarded()
				r.Out.Header.Set(HopHeader, "1")
			},
			FlushInterval: -1,
			ErrorLog:      logger,
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				msg := fmt.Sprintf("shinsoku microfrontends: %s owns %s, and %s is not answering (%v); start its %s task", a.Name, r.URL.Path, a.Address, err, a.Package+"#"+a.Task)
				http.Error(w, msg, http.StatusBadGateway)
			},
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(HopHeader) != "" {
			http.Error(w, "shinsoku microfrontends: this request already went through the proxy, so an application address points back at it", http.StatusLoopDetected)
			return
		}
		proxies[c.Route(dropDots(r.URL.EscapedPath())).Name].ServeHTTP(w, r)
	})
}

func dropDots(p string) string {
	if !strings.Contains(p, "/.") {
		return p
	}
	var out []string
	for s := range strings.SplitSeq(p, "/") {
		switch s {
		case "", ".":
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, s)
		}
	}
	return "/" + strings.Join(out, "/")
}

// Proxy is the local proxy of one configuration, listening on its port of the loopback interface.
type Proxy struct {
	srv  *http.Server
	ln   net.Listener
	done chan error
}

// Listen binds the proxy port and starts serving; it fails, before anything is served, when the port is taken.
func Listen(ctx context.Context, c Config, errLog io.Writer) (*Proxy, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(c.Port)))
	if err != nil {
		return nil, fmt.Errorf("%s: the proxy cannot listen on port %d: %w (fix: stop what holds it, or set options.localProxyPort)", c.File, c.Port, err)
	}
	p := &Proxy{
		srv: &http.Server{
			Handler:           Handler(c, errLog),
			ReadHeaderTimeout: 10 * time.Second,
			ErrorLog:          slog.NewLogLogger(slog.NewTextHandler(errLog, nil), slog.LevelWarn),
		},
		ln:   ln,
		done: make(chan error, 1),
	}
	go func() { p.done <- p.srv.Serve(ln) }()
	return p, nil
}

// Addr is the address the proxy listens on.
func (p *Proxy) Addr() string { return p.ln.Addr().String() }

// Close stops accepting, lets open requests finish until ctx ends, then closes every connection.
func (p *Proxy) Close(ctx context.Context) error {
	err := p.srv.Shutdown(ctx)
	if err != nil {
		err = p.srv.Close()
	}
	if served := <-p.done; !errors.Is(served, http.ErrServerClosed) {
		return served
	}
	return err
}
