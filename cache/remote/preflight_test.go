package remote_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/cache/remote"
)

type seen struct {
	mu   sync.Mutex
	reqs []*http.Request
}

func (s *seen) add(r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reqs = append(s.reqs, r.Clone(r.Context()))
}

func (s *seen) methods() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.reqs))
	for i, r := range s.reqs {
		out[i] = r.Method
	}
	return out
}

func backend(t *testing.T, token string) (*httptest.Server, *seen) {
	t.Helper()
	log := &seen{}
	inner := remote.Server{Dir: t.TempDir(), Token: token}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.add(r)
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, log
}

func front(t *testing.T, allow, location string, then http.Handler) (*httptest.Server, *seen) {
	t.Helper()
	log := &seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.add(r)
		if r.Method != http.MethodOptions {
			then.ServeHTTP(w, r)
			return
		}
		if allow != "" {
			w.Header().Set("Access-Control-Allow-Headers", allow)
		}
		if location != "" {
			w.Header().Set("Location", location+r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	return srv, log
}

func TestPreflightAsksOptionsFirstAndSendsTheTokenItAllows(t *testing.T) {
	back, backLog := backend(t, "")
	srv, log := front(t, "Content-Type, authorization", "", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, back.URL+r.URL.RequestURI(), http.StatusTemporaryRedirect)
	}))
	c := &remote.Client{API: srv.URL, Token: "tok", Preflight: true}
	if err := c.Put(t.Context(), "h1", []byte("body"), 1); err != nil {
		t.Fatal(err)
	}
	if body, found, err := c.Get(t.Context(), "h1"); err != nil || !found || string(body) != "body" {
		t.Fatalf("get: %q %v %v", body, found, err)
	}
	if got := strings.Join(log.methods(), " "); got != "OPTIONS PUT OPTIONS GET" {
		t.Fatalf("front saw %s", got)
	}
	log.mu.Lock()
	first, put := log.reqs[0], log.reqs[1]
	log.mu.Unlock()
	if first.Header.Get("Access-Control-Request-Method") != http.MethodPut || !strings.Contains(first.Header.Get("Access-Control-Request-Headers"), "Authorization") {
		t.Fatalf("preflight headers %v", first.Header)
	}
	if first.Header.Get("Authorization") != "" || put.Header.Get("Authorization") != "Bearer tok" {
		t.Fatalf("token on the preflight %q, on the put %q", first.Header.Get("Authorization"), put.Header.Get("Authorization"))
	}
	if got := strings.Join(backLog.methods(), " "); got != "PUT GET" {
		t.Fatalf("the redirects were not followed: store saw %s", got)
	}
}

func TestPreflightGoesWhereItsLocationPoints(t *testing.T) {
	back, backLog := backend(t, "")
	srv, log := front(t, "*", back.URL, http.NotFoundHandler())
	c := &remote.Client{API: srv.URL, Preflight: true}
	if err := c.Put(t.Context(), "h2", []byte("x"), 1); err != nil {
		t.Fatal(err)
	}
	if found, err := c.Exists(t.Context(), "h2"); err != nil || !found {
		t.Fatalf("exists: %v %v", found, err)
	}
	if got := strings.Join(log.methods(), " "); got != "OPTIONS OPTIONS" {
		t.Fatalf("front saw %s", got)
	}
	if got := strings.Join(backLog.methods(), " "); got != "PUT HEAD" {
		t.Fatalf("store saw %s", got)
	}
}

func TestPreflightThatDoesNotAllowAuthorizationGetsNoToken(t *testing.T) {
	back, backLog := backend(t, "")
	srv, _ := front(t, "Content-Type", back.URL, http.NotFoundHandler())
	c := &remote.Client{API: srv.URL, Token: "secret", Preflight: true}
	if err := c.Put(t.Context(), "h3", []byte("x"), 1); err != nil {
		t.Fatal(err)
	}
	backLog.mu.Lock()
	defer backLog.mu.Unlock()
	if len(backLog.reqs) != 1 {
		t.Fatalf("the store got %d requests", len(backLog.reqs))
	}
	if auth := backLog.reqs[0].Header.Get("Authorization"); auth != "" {
		t.Fatalf("the store got Authorization %q", auth)
	}
}

func TestPreflightNeverSendsTheTokenOverPlainHTTPToAnotherHost(t *testing.T) {
	srv, _ := front(t, "Authorization", "http://cache.example.invalid", http.NotFoundHandler())
	c := &remote.Client{API: srv.URL, Token: "secret", Preflight: true}
	if _, _, err := c.Get(t.Context(), "h4"); err == nil || !strings.Contains(err.Error(), "token is not sent") {
		t.Fatalf("err = %v", err)
	}
}

func TestWithoutPreflightARedirectIsNotFollowed(t *testing.T) {
	back, backLog := backend(t, "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, back.URL+r.URL.RequestURI(), http.StatusTemporaryRedirect)
	}))
	t.Cleanup(srv.Close)
	c := &remote.Client{API: srv.URL}
	if _, _, err := c.Get(t.Context(), "h6"); err == nil {
		t.Fatal("want an error for the redirect")
	}
	if n := len(backLog.methods()); n != 0 {
		t.Fatalf("the store got %d requests", n)
	}
}

func TestTheUploadBoundEndsAPutThatNeverAnswers(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); srv.Close() })
	c := &remote.Client{API: srv.URL, Timeout: time.Hour, UploadTimeout: 50 * time.Millisecond}
	if err := c.Put(t.Context(), "slow", []byte("x"), 1); err == nil {
		t.Fatal("want the upload bound to end the put")
	}
}

func TestARedirectToAnotherHostNeverCarriesTheToken(t *testing.T) {
	back, backLog := backend(t, "")
	srv, log := front(t, "Authorization", "", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, back.URL+r.URL.RequestURI(), http.StatusTemporaryRedirect)
	}))
	c := &remote.Client{API: srv.URL, Token: "secret", Preflight: true}
	if err := c.Put(t.Context(), "h7", []byte("x"), 1); err != nil {
		t.Fatal(err)
	}
	log.mu.Lock()
	sent := log.reqs[1].Header.Get("Authorization")
	log.mu.Unlock()
	backLog.mu.Lock()
	defer backLog.mu.Unlock()
	if sent != "Bearer secret" || len(backLog.reqs) != 1 || backLog.reqs[0].Header.Get("Authorization") != "" {
		t.Fatalf("front got %q; the other host got %d requests", sent, len(backLog.reqs))
	}
}

func TestAPreflightLocationOnAnotherHostGetsNoToken(t *testing.T) {
	back, backLog := backend(t, "")
	srv, _ := front(t, "Authorization", back.URL, http.NotFoundHandler())
	c := &remote.Client{API: srv.URL, Token: "secret", Preflight: true}
	if err := c.Put(t.Context(), "h8", []byte("x"), 1); err != nil {
		t.Fatal(err)
	}
	backLog.mu.Lock()
	defer backLog.mu.Unlock()
	if len(backLog.reqs) != 1 || backLog.reqs[0].Header.Get("Authorization") != "" {
		t.Fatalf("the Location host got the token: %d requests", len(backLog.reqs))
	}
}

func TestTheServerAnswersThePreflightWithoutTheToken(t *testing.T) {
	srv := httptest.NewServer(remote.Server{Dir: t.TempDir(), Token: "tok"})
	t.Cleanup(srv.Close)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodOptions, srv.URL+"/v8/artifacts/h9", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || !strings.Contains(resp.Header.Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Fatalf("%d %v", resp.StatusCode, resp.Header)
	}
	c := &remote.Client{API: srv.URL, Token: "tok", Preflight: true}
	if err := c.Put(t.Context(), "h9", []byte("x"), 1); err != nil {
		t.Fatal(err)
	}
	if body, found, err := c.Get(t.Context(), "h9"); err != nil || !found || string(body) != "x" {
		t.Fatalf("%q %v %v", body, found, err)
	}
}
