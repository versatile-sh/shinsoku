package microfrontends_test

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/microfrontends"
)

const sample = `{
  "$schema": "https://openapi.vercel.sh/microfrontends.json",
  "applications": {
    "web": {"development": {"local": 3000}},
    "docs": {"routing": [{"group": "docs", "paths": ["/docs", "/docs/:path*"]}], "development": {"local": "localhost:3001", "fallback": "example.com"}},
    "blog": {"packageName": "@acme/blog", "routing": [{"paths": ["/blog/:slug", "/b/:rest+"]}], "development": {"local": "http://127.0.0.1:3002", "task": "start"}}
  },
  "options": {"localProxyPort": 4000}
}`

func parse(t *testing.T, data string) microfrontends.Config {
	t.Helper()
	c, err := microfrontends.Parse("apps/web/microfrontends.json", []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestParseReadsTheApplicationsInFileOrder(t *testing.T) {
	c := parse(t, sample)
	if c.Port != 4000 || len(c.Apps) != 3 {
		t.Fatalf("%+v", c)
	}
	want := []struct{ name, pkg, task, addr string }{
		{"web", "web", "dev", "localhost:3000"},
		{"docs", "docs", "dev", "localhost:3001"},
		{"blog", "@acme/blog", "start", "127.0.0.1:3002"},
	}
	for i, w := range want {
		a := c.Apps[i]
		if a.Name != w.name || a.Package != w.pkg || a.Task != w.task || a.Address != w.addr {
			t.Errorf("app %d: %+v, want %+v", i, a, w)
		}
	}
	if !c.Apps[0].Default || c.Apps[1].Default {
		t.Errorf("default: %v %v", c.Apps[0].Default, c.Apps[1].Default)
	}
	notes := strings.Join(c.Notices, "\n")
	for _, n := range []string{"$schema", "applications.docs.development.fallback", "applications.docs.routing[0].group"} {
		if !strings.Contains(notes, n+" is ignored") {
			t.Errorf("no notice for %s in\n%s", n, notes)
		}
	}
}

func TestTheDefaultPortIs3024(t *testing.T) {
	if c := parse(t, `{"applications": {"web": {"development": {"local": 3000}}}}`); c.Port != 3024 {
		t.Fatalf("port %d", c.Port)
	}
}

func TestParseRefusesWhatWouldChangeRouting(t *testing.T) {
	for name, data := range map[string]string{
		"unknown key":        `{"applications": {"web": {"development": {"local": 3000}, "rewrites": []}}}`,
		"no default":         `{"applications": {"web": {"routing": [{"paths": ["/a"]}], "development": {"local": 3000}}}}`,
		"two defaults":       `{"applications": {"web": {"development": {"local": 3000}}, "docs": {"development": {"local": 3001}}}}`,
		"no port":            `{"applications": {"web": {"development": {}}}}`,
		"bad port":           `{"applications": {"web": {"development": {"local": 70000}}}}`,
		"optional parameter": `{"applications": {"web": {"development": {"local": 3000}}, "d": {"routing": [{"paths": ["/opt/:x?"]}], "development": {"local": 3001}}}}`,
		"regular expression": `{"applications": {"web": {"development": {"local": 3000}}, "d": {"routing": [{"paths": ["/v/:id(\\d+)"]}], "development": {"local": 3001}}}}`,
		"star in the middle": `{"applications": {"web": {"development": {"local": 3000}}, "d": {"routing": [{"paths": ["/a/:x*/b"]}], "development": {"local": 3001}}}}`,
		"same package":       `{"applications": {"web": {"development": {"local": 3000}}, "w2": {"packageName": "web", "routing": [{"paths": ["/a"]}], "development": {"local": 3001}}}}`,
		"no applications":    `{}`,
	} {
		if _, err := microfrontends.Parse("m.json", []byte(data)); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
}

func TestRouteMatchesWholeSegmentsCaseSensitively(t *testing.T) {
	c := parse(t, sample)
	for path, want := range map[string]string{
		"/":          "web",
		"/docs":      "docs",
		"/docs/":     "docs",
		"/docs/a/b":  "docs",
		"//docs":     "docs",
		"/docs//a":   "docs",
		"/docsx":     "web",
		"/DOCS":      "web",
		"/Docs/a":    "web",
		"/docs%2Fa":  "web",
		"/%64ocs":    "web",
		"/blog":      "web",
		"/blog/a":    "blog",
		"/blog/a/":   "blog",
		"/blog/a/b":  "web",
		"/b":         "web",
		"/b/x/y":     "blog",
		"/elsewhere": "web",
	} {
		if got := c.Route(path).Name; got != want {
			t.Errorf("%s -> %s, want %s", path, got, want)
		}
	}
}

func backend(t *testing.T, name string) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, name+" "+r.Host+" "+r.URL.RequestURI())
	}))
	t.Cleanup(s.Close)
	return strings.TrimPrefix(s.URL, "http://")
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func closedAddress(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

func TestHandlerProxiesToTheOwnerAndNeverFallsThroughWhenItIsDown(t *testing.T) {
	web := backend(t, "web")
	down := closedAddress(t)
	c := parse(t, `{"applications": {"web": {"development": {"local": "`+web+`"}}, "docs": {"routing": [{"paths": ["/docs/:path*"]}], "development": {"local": "`+down+`"}}}}`)
	proxy := httptest.NewServer(microfrontends.Handler(c, io.Discard))
	defer proxy.Close()
	code, body := get(t, proxy.URL+"/home?q=1")
	if code != http.StatusOK || body != "web "+strings.TrimPrefix(proxy.URL, "http://")+" /home?q=1" {
		t.Fatalf("web: %d %q", code, body)
	}
	code, body = get(t, proxy.URL+"/docs/intro")
	if code != http.StatusBadGateway || !strings.Contains(body, "docs owns /docs/intro") || strings.Contains(body, "web ") {
		t.Fatalf("a down application answered %d %q", code, body)
	}
}

func TestListenFailsWhenThePortIsTaken(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c := parse(t, `{"applications": {"web": {"development": {"local": 3000}}}, "options": {"localProxyPort": `+portOf(t, ln.Addr().String())+`}}`)
	if p, err := microfrontends.Listen(t.Context(), c, io.Discard); err == nil {
		p.Close(t.Context())
		t.Fatal("listened on a taken port")
	}
}

func TestCloseStopsServing(t *testing.T) {
	web := backend(t, "web")
	free := closedAddress(t)
	c := parse(t, `{"applications": {"web": {"development": {"local": "`+web+`"}}}, "options": {"localProxyPort": `+portOf(t, free)+`}}`)
	p, err := microfrontends.Listen(t.Context(), c, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := get(t, "http://"+p.Addr()+"/"); code != http.StatusOK || !strings.HasPrefix(body, "web ") {
		t.Fatalf("%d %q", code, body)
	}
	if err := p.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if conn, err := net.Dial("tcp", p.Addr()); err == nil {
		conn.Close()
		t.Fatal("the proxy still accepts after Close")
	}
}

func portOf(t *testing.T, addr string) string {
	t.Helper()
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func TestParseRefusesAmbiguousTargets(t *testing.T) {
	for name, data := range map[string]string{
		"the proxy port":   `{"applications": {"web": {"development": {"local": 3024}}}}`,
		"the proxy port 2": `{"applications": {"web": {"development": {"local": "127.0.0.1:4000"}}}, "options": {"localProxyPort": 4000}}`,
		"same address":     `{"applications": {"web": {"development": {"local": 3000}}, "docs": {"routing": [{"paths": ["/d"]}], "development": {"local": "127.0.0.1:3000"}}}}`,
		"same key":         `{"applications": {"web": {"development": {"local": 3000}}, "web": {"packageName": "other", "routing": [{"paths": ["/d"]}], "development": {"local": 3001}}}}`,
	} {
		if _, err := microfrontends.Parse("m.json", []byte(data)); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
}

func TestClaimsReadsABrokenFileLeniently(t *testing.T) {
	got := microfrontends.Claims([]byte(`{"applications": {"web": {"rewrites": 1}, "docs": {"packageName": "@acme/docs", "development": {"task": "start"}}}}`))
	if strings.Join(got, ",") != "@acme/docs#start,web#dev" {
		t.Fatalf("%v", got)
	}
}

func TestRouteResolvesDotSegmentsBeforeMatching(t *testing.T) {
	web := backend(t, "web")
	docs := backend(t, "docs")
	c := parse(t, `{"applications": {"web": {"development": {"local": "`+web+`"}}, "docs": {"routing": [{"paths": ["/docs/:path*"]}], "development": {"local": "`+docs+`"}}}}`)
	proxy := httptest.NewServer(microfrontends.Handler(c, io.Discard))
	defer proxy.Close()
	for target, want := range map[string]string{"/docs/../x": "web", "/x/../docs/a": "docs", "/../docs/./a": "docs", "/docs/a/../../..": "web"} {
		conn, err := net.Dial("tcp", strings.TrimPrefix(proxy.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(conn, "GET "+target+" HTTP/1.1\r\nHost: h\r\nConnection: close\r\n\r\n")
		b, _ := io.ReadAll(conn)
		conn.Close()
		if !strings.Contains(string(b), "\r\n\r\n"+want+" ") {
			t.Errorf("%s did not reach %s:\n%s", target, want, b)
		}
	}
}

func TestARequestThatLoopsBackIsRefused(t *testing.T) {
	c := parse(t, `{"applications": {"web": {"development": {"local": "`+closedAddress(t)+`"}}}}`)
	proxy := httptest.NewServer(microfrontends.Handler(c, io.Discard))
	defer proxy.Close()
	req, _ := http.NewRequest(http.MethodGet, proxy.URL+"/", nil)
	req.Header.Set(microfrontends.HopHeader, "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusLoopDetected {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestAWebSocketUpgradePassesThrough(t *testing.T) {
	ws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "websocket" || r.Header.Get(microfrontends.HopHeader) == "" {
			http.Error(w, "no upgrade", http.StatusBadRequest)
			return
		}
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		io.WriteString(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		rw.Flush()
		buf := make([]byte, 4)
		if _, err := io.ReadFull(rw, buf); err == nil {
			rw.Write(buf)
			rw.Flush()
		}
	}))
	defer ws.Close()
	c := parse(t, `{"applications": {"web": {"development": {"local": "`+strings.TrimPrefix(ws.URL, "http://")+`"}}}}`)
	proxy := httptest.NewServer(microfrontends.Handler(c, io.Discard))
	defer proxy.Close()
	conn, err := net.Dial("tcp", strings.TrimPrefix(proxy.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "GET /_next/hmr HTTP/1.1\r\nHost: h\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
	head := make([]byte, 0, 256)
	one := make([]byte, 1)
	for !strings.HasSuffix(string(head), "\r\n\r\n") {
		if _, err := conn.Read(one); err != nil {
			t.Fatalf("reading the upgrade: %v after %q", err, head)
		}
		head = append(head, one[0])
	}
	if !strings.HasPrefix(string(head), "HTTP/1.1 101") {
		t.Fatalf("no 101: %q", head)
	}
	io.WriteString(conn, "ping")
	echo := make([]byte, 4)
	if _, err := io.ReadFull(conn, echo); err != nil || string(echo) != "ping" {
		t.Fatalf("echo %q %v", echo, err)
	}
}
