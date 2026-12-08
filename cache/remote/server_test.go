package remote_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/cache/remote"
)

func statusWithHost(t *testing.T, url, host, token string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url+"/v8/artifacts/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestAServerWithoutATokenAnswersOnlyRequestsAddressedToALoopbackHost(t *testing.T) {
	open := httptest.NewServer(remote.Server{Dir: t.TempDir()})
	t.Cleanup(open.Close)
	for host, want := range map[string]int{
		"localhost:8080": http.StatusOK, "LOCALHOST": http.StatusOK, "127.0.0.1:8080": http.StatusOK, "127.1.2.3": http.StatusOK, "[::1]:8080": http.StatusOK,
		"[127.0.0.1]:8080": http.StatusForbidden, "[localhost]:80": http.StatusForbidden, "[::1]:80:80": http.StatusForbidden,
		"attacker.example": http.StatusForbidden, "attacker.example:8080": http.StatusForbidden, "localhost.attacker.example": http.StatusForbidden, "10.0.0.1:8080": http.StatusForbidden,
	} {
		if got := statusWithHost(t, open.URL, host, ""); got != want {
			t.Errorf("host %q: %d, want %d", host, got, want)
		}
	}
	guarded := httptest.NewServer(remote.Server{Dir: t.TempDir(), Token: "tok"})
	t.Cleanup(guarded.Close)
	if got := statusWithHost(t, guarded.URL, "cache.example", "tok"); got != http.StatusOK {
		t.Fatalf("a server with a token answers any host: %d", got)
	}
}

func TestLoopbackHostAcceptsOnlyLocalhostAndLoopbackAddresses(t *testing.T) {
	for host, want := range map[string]bool{"localhost": true, "127.0.0.1": true, "127.255.0.9": true, "::1": true, "[::1]": true, "": false, "0.0.0.0": false, "example.com": false, "192.0.2.1": false, "localhost.example": false,
		"[localhost]": false, "[127.0.0.1]": false, "[localhost": false, "[::1": false, "::1]": false, "[::ffff:127.0.0.1]": true} {
		if got := remote.LoopbackHost(host); got != want {
			t.Errorf("%q: %v", host, got)
		}
	}
}

func TestTheServerRefusesAnUploadOverItsLimitAndAStorePastItsBound(t *testing.T) {
	srv := httptest.NewServer(remote.Server{Dir: t.TempDir(), MaxUpload: 8 << 10, MaxStore: 32 << 10})
	t.Cleanup(srv.Close)
	c := &remote.Client{API: srv.URL, Timeout: 5 * time.Second}
	if err := c.Put(t.Context(), "big", make([]byte, 8<<10+1), 1); err == nil || !strings.Contains(err.Error(), "413") {
		t.Fatalf("over the upload limit: %v", err)
	}
	if err := c.Put(t.Context(), "a", make([]byte, 8<<10), 1); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"e1", "e2"} {
		if err := c.Put(t.Context(), h, nil, 1); err != nil {
			t.Fatalf("%s: %v", h, err)
		}
	}
	if err := c.Put(t.Context(), "e3", nil, 1); err == nil || !strings.Contains(err.Error(), "507") {
		t.Fatalf("an empty artifact still takes room in the store: %v", err)
	}
	if err := c.Put(t.Context(), "a", make([]byte, 4<<10), 1); err != nil {
		t.Fatalf("replacing an artifact counts its new size only: %v", err)
	}
	if err := c.Put(t.Context(), "e3", nil, 1); err != nil {
		t.Fatalf("the room a smaller replacement freed: %v", err)
	}
	if _, found, _ := c.Get(t.Context(), "big"); found {
		t.Fatal("a refused upload was kept")
	}
}

func TestAnUploadInFlightHoldsItsRoomInTheStore(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(remote.Server{Dir: dir, MaxStore: 24 << 10})
	t.Cleanup(srv.Close)
	pr, pw := io.Pipe()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, srv.URL+"/v8/artifacts/slow", pr)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = 12 << 10
	done := make(chan int, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			done <- 0
			return
		}
		resp.Body.Close()
		done <- resp.StatusCode
	}()
	if _, err := pw.Write(make([]byte, 1<<10)); err != nil {
		t.Fatal(err)
	}
	waitForFile(t, filepath.Join(dir, "slow.*.tmp"))
	c := &remote.Client{API: srv.URL, Timeout: 5 * time.Second}
	if err := c.Put(t.Context(), "other", make([]byte, 8<<10), 1); err == nil || !strings.Contains(err.Error(), "507") {
		t.Fatalf("the room of the upload in flight was given away: %v", err)
	}
	if _, err := pw.Write(make([]byte, 11<<10)); err != nil {
		t.Fatal(err)
	}
	pw.Close()
	if code := <-done; code != http.StatusAccepted {
		t.Fatalf("the upload in flight: %d", code)
	}
}

func TestTheServerSweepsTemporaryFilesLeftByAnEarlierRun(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"h1.0011223344556677.tmp", "h1.0011223344556677.tmp.meta"} {
		if err := os.WriteFile(filepath.Join(dir, name), make([]byte, 64<<10), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(remote.Server{Dir: dir, MaxStore: 16 << 10})
	t.Cleanup(srv.Close)
	c := &remote.Client{API: srv.URL, Timeout: 5 * time.Second}
	if err := c.Put(t.Context(), "fresh", []byte("x"), 1); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp") {
			t.Fatalf("a stale temporary file was kept: %s", e.Name())
		}
	}
}

func TestTheServerNeverPairsAnArtifactWithTheMetadataOfAnother(t *testing.T) {
	c, dir := newPair(t, "", nil)
	c.SignKey = []byte("0123456789abcdef0123456789abcdef")
	if err := c.Put(t.Context(), "m1", []byte("payload"), 7); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "m1.artifact"), []byte("other body"), 0o600); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(strings.TrimSuffix(c.API, "/") + "/v8/artifacts/m1")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("x-artifact-tag") != "" || resp.Header.Get("x-artifact-duration") != "0" {
		t.Fatalf("the metadata of the replaced artifact was served: %v", resp.Header)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") || strings.HasSuffix(e.Name(), ".tmp.meta") {
			t.Fatalf("a temporary file was left: %s", e.Name())
		}
	}
}

func TestTheClientNeverSendsTheTokenOverPlainHTTPToAHostThatIsNotLoopback(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); w.WriteHeader(http.StatusNotFound) }))
	t.Cleanup(srv.Close)
	proxy, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c := &remote.Client{API: "http://cache.example", Token: "s3cr3t-token", Timeout: time.Second, HTTP: &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}}
	_, _, err = c.Get(t.Context(), "h1")
	if err == nil || !strings.Contains(err.Error(), "https") || strings.Contains(err.Error(), "s3cr3t") || calls.Load() != 0 {
		t.Fatalf("err %v after %d calls", err, calls.Load())
	}
	c.Token = ""
	if _, _, err := c.Get(t.Context(), "h1"); err != nil || calls.Load() != 1 {
		t.Fatalf("without a token plain http is allowed: %v after %d calls", err, calls.Load())
	}
}

type gatedBody struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
	done    bool
}

func (b *gatedBody) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.started) })
	<-b.release
	if b.done || len(p) == 0 {
		return 0, io.EOF
	}
	b.done = true
	p[0] = 'x'
	return 1, io.EOF
}

func putDirect(t *testing.T, h http.Handler, hash string, body io.Reader, size int64) int {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "http://127.0.0.1/v8/artifacts/"+hash, body)
	req.ContentLength = size
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestTwoSpellingsOfOneStoreFolderShareOneTotal(t *testing.T) {
	dir := t.TempDir()
	plain := remote.Server{Dir: dir, MaxStore: 12 << 10}
	other := remote.Server{Dir: dir + string(filepath.Separator) + ".", MaxStore: 12 << 10}
	if code := putDirect(t, other, "h0", bytes.NewReader(make([]byte, 16<<10)), 16<<10); code != http.StatusInsufficientStorage {
		t.Fatalf("setup: %d", code)
	}
	if code := putDirect(t, plain, "h1", strings.NewReader("x"), 1); code != http.StatusAccepted {
		t.Fatalf("first upload: %d", code)
	}
	if code := putDirect(t, other, "h2", strings.NewReader("x"), 1); code != http.StatusInsufficientStorage {
		t.Fatalf("a second spelling of the folder kept its own total and let the store pass its bound: %d", code)
	}
}

func TestConcurrentUploadsOfOneHashCreditTheOldArtifactOnce(t *testing.T) {
	srv := remote.Server{Dir: t.TempDir(), MaxStore: 24<<10 - 1}
	if code := putDirect(t, srv, "h", strings.NewReader("x"), 1); code != http.StatusAccepted {
		t.Fatalf("setup: %d", code)
	}
	first := &gatedBody{started: make(chan struct{}), release: make(chan struct{})}
	done := make(chan int, 1)
	go func() { done <- putDirect(t, srv, "h", first, 1) }()
	<-first.started
	second := putDirect(t, srv, "h", strings.NewReader("x"), 1)
	close(first.release)
	if code := <-done; code != http.StatusAccepted {
		t.Fatalf("the first upload: %d", code)
	}
	if second != http.StatusInsufficientStorage {
		t.Fatalf("both uploads of one hash were credited the old artifact, so the store passed its bound: %d", second)
	}
}

func waitForFile(t *testing.T, glob string) {
	t.Helper()
	stop := time.Now().Add(30 * time.Second)
	for {
		if found, _ := filepath.Glob(glob); len(found) > 0 {
			return
		}
		if time.Now().After(stop) {
			t.Fatalf("no file matched %s: the upload never started", glob)
		}
		time.Sleep(time.Millisecond)
	}
}
