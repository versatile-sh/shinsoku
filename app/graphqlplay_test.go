package app_test

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/app"
)

func startPlayground(t *testing.T, env app.Env) (string, func() int) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	out, in := io.Pipe()
	done := make(chan int, 1)
	go func() {
		done <- app.Run(ctx, env, []string{"query", "--playground"}, in, io.Discard)
		_ = in.Close()
	}()
	line, err := bufio.NewReader(out).ReadString('\n')
	go func() { _, _ = io.Copy(io.Discard, out) }()
	_, rest, found := strings.Cut(line, "http://")
	addr, _, ok := strings.Cut(rest, "/")
	if err != nil || !found || !ok {
		cancel()
		t.Fatalf("no address in %q: %v", line, err)
	}
	return "http://" + addr, func() int {
		cancel()
		select {
		case code := <-done:
			return code
		case <-time.After(10 * time.Second):
			t.Fatal("the playground did not stop after its context was cancelled")
			return -1
		}
	}
}

func post(t *testing.T, url, host, kind, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url+"/graphql", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	req.Header.Set("Content-Type", kind)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

func TestGraphQLPlaygroundServesThePageAndAnswersQueriesOnLoopbackOnly(t *testing.T) {
	dir, extra := filterProject(t)
	url, stop := startPlayground(t, newEnv(t, dir, extra...))
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(page), "<textarea") || resp.Header.Get("Content-Security-Policy") == "" {
		t.Fatalf("page: %d %v\n%s", resp.StatusCode, resp.Header, page)
	}
	if code, body := post(t, url, "", "application/json", `{"query":"query($n: String!) { package(name: $n) { name } }","variables":{"n":"d"}}`); code != http.StatusOK || !strings.Contains(body, `"name":"d"`) {
		t.Fatalf("query: %d %s", code, body)
	}
	if code, body := post(t, url, "", "application/json", `{"query":"{ nope }"}`); code != http.StatusBadRequest || !strings.Contains(body, `"errors"`) {
		t.Fatalf("bad query: %d %s", code, body)
	}
	if code, _ := post(t, url, "attacker.example:80", "application/json", `{"query":"{ packages { length } }"}`); code != http.StatusForbidden {
		t.Fatalf("a foreign Host header got %d", code)
	}
	if code, _ := post(t, url, "localhost:1", "application/json", `{"query":"{ packages { length } }"}`); code != http.StatusForbidden {
		t.Fatalf("a loopback Host header on another port got %d", code)
	}
	if code, _ := post(t, url, "", "text/plain", `{"query":"{ packages { length } }"}`); code != http.StatusUnsupportedMediaType {
		t.Fatalf("a form-style post got %d", code)
	}
	if code := stop(); code != app.ExitOK {
		t.Fatalf("exit %d after Ctrl-C", code)
	}
}

func TestGraphQLPlaygroundRefusesWhatItCannotServe(t *testing.T) {
	dir, extra := filterProject(t)
	env := newEnv(t, dir, extra...)
	for _, args := range [][]string{
		{"query", "--playground", "--addr", "0.0.0.0:0"},
		{"query", "--playground", "--addr", "example.com:0"},
		{"query", "--playground", "--addr", "localhost.example.com:0"},
		{"query", "--addr", "127.0.0.1:0"},
		{"query", "--playground", "{ packages { length } }"},
		{"query", "--playground", "--schema"},
	} {
		if r := cli(t, env, args...); r.code != app.ExitUsage {
			t.Errorf("%v: exit %d\n%s%s", args, r.code, r.stdout, r.stderr)
		}
	}
}
