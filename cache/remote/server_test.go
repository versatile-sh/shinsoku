package remote_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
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
	for host, want := range map[string]bool{"localhost": true, "127.0.0.1": true, "127.255.0.9": true, "::1": true, "[::1]": true, "": false, "0.0.0.0": false, "example.com": false, "192.0.2.1": false, "localhost.example": false} {
		if got := remote.LoopbackHost(host); got != want {
			t.Errorf("%q: %v", host, got)
		}
	}
}

func TestTheServerRefusesAnUploadOverItsLimitAndAStorePastItsBound(t *testing.T) {
	srv := httptest.NewServer(remote.Server{Dir: t.TempDir(), MaxUpload: 8, MaxStore: 12})
	t.Cleanup(srv.Close)
	c := &remote.Client{API: srv.URL, Timeout: 5 * time.Second}
	if err := c.Put(t.Context(), "big", []byte("123456789"), 1); err == nil || !strings.Contains(err.Error(), "413") {
		t.Fatalf("over the upload limit: %v", err)
	}
	if err := c.Put(t.Context(), "a", []byte("12345678"), 1); err != nil {
		t.Fatal(err)
	}
	if err := c.Put(t.Context(), "b", []byte("12345"), 1); err == nil || !strings.Contains(err.Error(), "507") {
		t.Fatalf("past the store bound: %v", err)
	}
	if err := c.Put(t.Context(), "a", []byte("1234567"), 1); err != nil {
		t.Fatalf("replacing an artifact counts its new size only: %v", err)
	}
	if _, found, _ := c.Get(t.Context(), "b"); found {
		t.Fatal("a refused upload was kept")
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
