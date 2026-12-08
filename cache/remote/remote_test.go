package remote_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cachefs "github.com/versatile-sh/shinsoku/cache/fs"
	"github.com/versatile-sh/shinsoku/cache/remote"
	"github.com/versatile-sh/shinsoku/port"
)

func TestPackedMembersComeBackThroughZstdAndGzip(t *testing.T) {
	in := []remote.Member{{Name: "a/b.txt", Mode: 0o644, Data: []byte("hello")}, {Name: "empty", Mode: 0o600}, {Name: "big", Mode: 0o755, Data: bytes.Repeat([]byte("x"), 300<<10)}}
	body, err := remote.Pack(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := remote.Unpack(body)
	if err != nil || len(out) != 3 || out[0].Name != "a/b.txt" || string(out[0].Data) != "hello" || len(out[2].Data) != 300<<10 || out[2].Mode != 0o755 {
		t.Fatalf("round trip: %v %+v", err, out)
	}
}

func TestAnArchiveInAnUnreadableFormIsRefused(t *testing.T) {
	for name, body := range map[string][]byte{
		"empty":            nil,
		"text":             []byte("not an archive"),
		"compressed block": {0x28, 0xb5, 0x2f, 0xfd, 0xe0, 1, 0, 0, 0, 0, 0, 0, 0, 0x05, 0, 0, 'a'},
		"truncated zstd":   {0x28, 0xb5, 0x2f, 0xfd, 0xe0, 1},
		"bad gzip":         {0x1f, 0x8b, 0, 0},
	} {
		if _, err := remote.Unpack(body); err == nil {
			t.Fatalf("%s: want an error", name)
		}
	}
}

func newPair(t *testing.T, token string, h func(http.Handler) http.Handler) (*remote.Client, string) {
	t.Helper()
	dir := t.TempDir()
	var handler http.Handler = remote.Server{Dir: dir, Token: token}
	if h != nil {
		handler = h(handler)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &remote.Client{API: srv.URL, Token: token, Team: "team_1", Timeout: 5 * time.Second}, dir
}

func TestAnArtifactIsWrittenReadAndAMissingOneIsAMiss(t *testing.T) {
	c, _ := newPair(t, "secret", nil)
	ctx := t.Context()
	if _, found, err := c.Get(ctx, "abc123"); err != nil || found {
		t.Fatalf("missing: %v %v", found, err)
	}
	if err := c.Put(ctx, "abc123", []byte("body"), 42); err != nil {
		t.Fatal(err)
	}
	body, found, err := c.Get(ctx, "abc123")
	if err != nil || !found || string(body) != "body" {
		t.Fatalf("get: %q %v %v", body, found, err)
	}
	if ok, err := c.Exists(ctx, "abc123"); err != nil || !ok {
		t.Fatalf("exists: %v %v", ok, err)
	}
	if ok, err := c.Exists(ctx, "nope"); err != nil || ok {
		t.Fatalf("exists missing: %v %v", ok, err)
	}
}

func TestTheServerRefusesAWrongTokenAndABadHash(t *testing.T) {
	c, _ := newPair(t, "secret", nil)
	bad := *c
	bad.Token = "other"
	if _, _, err := bad.Get(t.Context(), "abc"); err == nil || strings.Contains(err.Error(), "other") {
		t.Fatalf("wrong token: %v", err)
	}
	if err := c.Put(t.Context(), "../escape", []byte("x"), 1); err == nil {
		t.Fatal("a path-like hash must be refused")
	}
}

func TestTheClientSendsTheTeamTheTokenAndTheDuration(t *testing.T) {
	var mu sync.Mutex
	var got *http.Request
	c, _ := newPair(t, "", func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			got = r.Clone(r.Context())
			mu.Unlock()
			next.ServeHTTP(w, r)
		})
	})
	c.Token = "tok"
	if err := c.Put(t.Context(), "h1", []byte("x"), 7); err != nil {
		t.Fatal(err)
	}
	if got.URL.Path != "/v8/artifacts/h1" || got.URL.Query().Get("teamId") != "team_1" || got.Header.Get("Authorization") != "Bearer tok" || got.Header.Get("x-artifact-duration") != "7" || got.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("request: %s %v", got.URL, got.Header)
	}
	c.Team = "acme"
	_, _, _ = c.Get(t.Context(), "h1")
	if got.URL.Query().Get("slug") != "acme" || got.URL.Query().Get("teamId") != "" {
		t.Fatalf("slug: %s", got.URL)
	}
}

func TestASignedArtifactIsReadAndATamperedOrUnsignedOneIsNever(t *testing.T) {
	c, dir := newPair(t, "", nil)
	c.SignKey = []byte("0123456789abcdef0123456789abcdef")
	if err := c.Put(t.Context(), "sig1", []byte("payload"), 1); err != nil {
		t.Fatal(err)
	}
	if body, found, err := c.Get(t.Context(), "sig1"); err != nil || !found || string(body) != "payload" {
		t.Fatalf("signed read: %q %v %v", body, found, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sig1.artifact"), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if body, _, err := c.Get(t.Context(), "sig1"); !errors.Is(err, remote.ErrSignature) || body != nil {
		t.Fatalf("tampered: %q %v", body, err)
	}
	plain := *c
	plain.SignKey = nil
	if err := plain.Put(t.Context(), "sig2", []byte("unsigned"), 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Get(t.Context(), "sig2"); !errors.Is(err, remote.ErrSignature) {
		t.Fatalf("unsigned under a key: %v", err)
	}
	other := *c
	other.SignKey = []byte("ffffffffffffffffffffffffffffffff")
	if _, _, err := other.Get(t.Context(), "sig1"); !errors.Is(err, remote.ErrSignature) {
		t.Fatalf("wrong key: %v", err)
	}
}

func TestARequestThatNeverAnswersEndsAtTheTimeout(t *testing.T) {
	release := make(chan struct{})
	c, _ := newPair(t, "", func(http.Handler) http.Handler {
		return http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		})
	})
	t.Cleanup(func() { close(release) })
	c.Timeout = 50 * time.Millisecond
	if _, _, err := c.Get(t.Context(), "slow"); err == nil {
		t.Fatal("want a timeout")
	}
}

func TestTheTagFollowsTheV2Layout(t *testing.T) {
	a := remote.Tag([]byte("k"), "h", "t", []byte("b"))
	if a == remote.Tag([]byte("k"), "h", "t2", []byte("b")) || a == remote.Tag([]byte("k"), "h2", "t", []byte("b")) || a != remote.Tag([]byte("k"), "h", "t", []byte("b")) {
		t.Fatal("the tag must depend on hash, team and body only")
	}
}

func TestTheHashCoversThePlatform(t *testing.T) {
	if remote.Hash("k1") == remote.Hash("k2") || len(remote.Hash("k1")) != 64 {
		t.Fatal("hash shape")
	}
}

type tierFixture struct {
	tier  *remote.Tier
	local cachefs.Cache
}

func newTier(t *testing.T, c *remote.Client, read, write bool) tierFixture {
	t.Helper()
	local := cachefs.Cache{Root: t.TempDir()}
	return tierFixture{tier: &remote.Tier{Context: t.Context, Local: local, Client: c, LocalRead: true, Read: read, Write: write}, local: local}
}

const key = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func store(t *testing.T, f tierFixture, content string) port.CacheEntry {
	t.Helper()
	src := filepath.Join(t.TempDir(), "in")
	if err := os.WriteFile(src, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(log, []byte("log line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	digests, err := f.tier.Stage(key, "tok", []port.Blob{{Name: remote.LogBlob, Path: log}, {Name: remote.BlobName(0), Path: src}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.tier.Commit(key, "tok"); err != nil {
		t.Fatal(err)
	}
	e := port.CacheEntry{Key: key, Step: "build", Status: "passed", HasLog: true, Restores: true, WallMS: 9, Files: []port.OutputFile{{Path: "dist/a.js", Digest: digests[1], Mode: 0o755}}}
	if err := f.tier.Put(key, e); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestAResultWrittenByOneMachineIsServedToAnotherThroughTheRemote(t *testing.T) {
	c, _ := newPair(t, "", nil)
	a := newTier(t, c, false, true)
	want := store(t, a, "built")
	b := newTier(t, c, true, false)
	got, hit, err := b.tier.Get(key)
	if err != nil || !hit || got.Step != "build" || got.Files[0].Digest != want.Files[0].Digest {
		t.Fatalf("remote hit: %+v %v %v\n%s", got, hit, err, b.tier.Drain())
	}
	in, err := b.tier.Open(key, remote.BlobName(0))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(in)
	in.Close()
	if string(data) != "built" {
		t.Fatalf("restored %q", data)
	}
	if _, hit, _ := b.local.Get(key); !hit {
		t.Fatal("the remote hit must be kept locally")
	}
}

func TestALocalHitNeverTouchesTheNetwork(t *testing.T) {
	var calls atomic.Int32
	c, _ := newPair(t, "", func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); next.ServeHTTP(w, r) })
	})
	f := newTier(t, c, true, false)
	store(t, f, "built")
	if _, hit, _ := f.tier.Get(key); !hit || calls.Load() != 0 {
		t.Fatalf("hit %v after %d calls", hit, calls.Load())
	}
}

func TestAnUnreachableRemoteIsAMissWithOneWarningAndNoFurtherCalls(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	f := newTier(t, &remote.Client{API: srv.URL, Timeout: time.Second}, true, true)
	for range 3 {
		if _, hit, err := f.tier.Get(key); hit || err != nil {
			t.Fatalf("want a plain miss: %v %v", hit, err)
		}
	}
	warn := f.tier.Drain()
	if calls.Load() != 1 || strings.Count(warn, "remote read failed") != 1 || !strings.Contains(warn, "local cache") {
		t.Fatalf("calls %d, warning %q", calls.Load(), warn)
	}
	if err := f.tier.Put(key, port.CacheEntry{Key: key}); err != nil {
		t.Fatalf("a remote failure must not fail the store: %v", err)
	}
}

func TestAnArtifactWhoseFileDoesNotMatchItsDigestIsAMissAndNothingIsKept(t *testing.T) {
	c, dir := newPair(t, "", nil)
	a := newTier(t, c, false, true)
	store(t, a, "built")
	members := mustUnpackFile(t, filepath.Join(dir, remote.Hash(key)+".artifact"))
	for i := range members {
		if members[i].Name == "dist/a.js" {
			members[i].Data = []byte("evil")
		}
	}
	body, err := remote.Pack(members)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Put(t.Context(), remote.Hash(key), body, 1); err != nil {
		t.Fatal(err)
	}
	b := newTier(t, c, true, false)
	if _, hit, err := b.tier.Get(key); hit || err != nil || !strings.Contains(b.tier.Drain(), "digest") {
		t.Fatalf("hit %v err %v warn %q", hit, err, b.tier.Drain())
	}
	if _, hit, _ := b.local.Get(key); hit {
		t.Fatal("a bad artifact must leave no local entry")
	}
}

func TestAnArtifactForAnotherKeyOrWithoutAnEntryIsAMiss(t *testing.T) {
	c, _ := newPair(t, "", nil)
	other, _ := remote.Pack([]remote.Member{{Name: "x", Data: []byte("x")}})
	if err := c.Put(t.Context(), remote.Hash(key), other, 1); err != nil {
		t.Fatal(err)
	}
	f := newTier(t, c, true, false)
	if _, hit, err := f.tier.Get(key); hit || err != nil || f.tier.Drain() == "" {
		t.Fatalf("hit %v err %v", hit, err)
	}
}

func TestASignatureMismatchIsAMissAndTheRunKeepsUsingTheRemote(t *testing.T) {
	c, dir := newPair(t, "", nil)
	c.SignKey = []byte("0123456789abcdef0123456789abcdef")
	a := newTier(t, c, false, true)
	store(t, a, "built")
	if err := os.WriteFile(filepath.Join(dir, remote.Hash(key)+".artifact"), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := newTier(t, c, true, false)
	if _, hit, err := b.tier.Get(key); hit || err != nil || !strings.Contains(b.tier.Drain(), "signature") {
		t.Fatalf("hit %v err %v warn %q", hit, err, b.tier.Drain())
	}
}

func mustUnpackFile(t *testing.T, p string) []remote.Member {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	m, err := remote.Unpack(data)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestTheServerAnswersStatusQueryAndEvents(t *testing.T) {
	c, _ := newPair(t, "", nil)
	if err := c.Put(t.Context(), "q1", []byte("abc"), 5); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(remote.Server{Dir: t.TempDir()})
	t.Cleanup(srv.Close)
	resp, err := http.Get(srv.URL + "/v8/artifacts/status")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(data), "enabled") {
		t.Fatalf("status %s", data)
	}
	resp, err = http.Post(srv.URL+"/v8/artifacts", "application/json", strings.NewReader(`{"hashes":["nope"]}`))
	if err != nil {
		t.Fatal(err)
	}
	data, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(data), "not found") {
		t.Fatalf("query %s", data)
	}
	resp, err = http.Post(srv.URL+"/v8/artifacts/events", "application/json", strings.NewReader(`[]`))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("events %v", err)
	}
	resp.Body.Close()
}

func putEntry(t *testing.T, c *remote.Client, e map[string]any) {
	t.Helper()
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	body, err := remote.Pack([]remote.Member{{Name: ".shinsoku/entry.json", Mode: 0o644, Data: data}, {Name: "dist/a.js", Mode: 0o644, Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Put(t.Context(), remote.Hash(key), body, 1); err != nil {
		t.Fatal(err)
	}
}

func TestARemoteEntryThatIsNotAPlainPassingResultIsAMiss(t *testing.T) {
	sum := sha256.Sum256([]byte("x"))
	digest := hex.EncodeToString(sum[:])
	for name, e := range map[string]map[string]any{
		"setuid file":  {"key": key, "status": "passed", "files": []map[string]any{{"path": "dist/a.js", "digest": digest, "mode": 0o4755}}},
		"failed":       {"key": key, "status": "failed", "exit_code": 1},
		"nonzero exit": {"key": key, "status": "passed", "exit_code": 3},
		"listed twice": {"key": key, "status": "passed", "files": []map[string]any{{"path": "dist/a.js", "digest": digest, "mode": 0o644}, {"path": "dist/a.js", "digest": digest, "mode": 0o644}}},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := newPair(t, "", nil)
			putEntry(t, c, e)
			f := newTier(t, c, true, false)
			if _, hit, err := f.tier.Get(key); hit || err != nil || f.tier.Drain() == "" {
				t.Fatalf("hit %v err %v", hit, err)
			}
			if _, hit, _ := f.local.Get(key); hit {
				t.Fatal("a refused entry must leave no local entry")
			}
		})
	}
}

func TestARemoteEntryIsKeptLocallyWithItsOriginAndWithoutTheRemoteTree(t *testing.T) {
	sum := sha256.Sum256([]byte("x"))
	c, _ := newPair(t, "", nil)
	putEntry(t, c, map[string]any{"key": key, "step": "build", "status": "passed", "tree": "forged", "commit": "forged", "run": "forged", "run_dir": "/forged", "signed": true, "signed_by": "forged",
		"files": []map[string]any{{"path": "dist/a.js", "digest": hex.EncodeToString(sum[:]), "mode": 0o644}}})
	f := newTier(t, c, true, false)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	f.tier.Now = func() time.Time { return now }
	got, hit, err := f.tier.Get(key)
	if err != nil || !hit {
		t.Fatalf("hit %v err %v %s", hit, err, f.tier.Drain())
	}
	kept, _, _ := f.local.Get(key)
	for _, e := range []port.CacheEntry{got, kept} {
		if !e.Remote || e.SignedBy != "" || e.Tree != "" || e.Commit != "" || e.RunDir != "" || e.Run == "forged" || !e.Time.Equal(now) {
			t.Fatalf("the remote entry kept fields it may not set: %+v", e)
		}
	}
}

func gzipTar(t *testing.T, members []remote.Member) []byte {
	t.Helper()
	var raw bytes.Buffer
	tw := tar.NewWriter(&raw)
	for _, m := range members {
		if err := tw.WriteHeader(&tar.Header{Name: m.Name, Mode: m.Mode, Size: int64(len(m.Data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(m.Data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	if _, err := zw.Write(raw.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestEachStopsAtTheSizeLimitInsteadOfInflatingTheArchive(t *testing.T) {
	big := []remote.Member{{Name: "zeros", Mode: 0o644, Data: make([]byte, 4<<20)}}
	packed, err := remote.Pack(big)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{"gzip": gzipTar(t, big), "zstd": packed} {
		var read int64
		err := remote.Each(bytes.NewReader(body), 1<<20, func(_ string, _ int64, data io.Reader) error {
			n, err := io.Copy(io.Discard, data)
			read += n
			return err
		})
		if !errors.Is(err, remote.ErrUnsupported) || read > 1<<20 {
			t.Fatalf("%s: err %v after %d bytes", name, err, read)
		}
	}
	if err := remote.Each(bytes.NewReader(packed), 8<<20, func(string, int64, io.Reader) error { return nil }); err != nil {
		t.Fatalf("within the limit: %v", err)
	}
}

func TestARemoteArtifactOverTheLimitIsAMissAndNothingIsKept(t *testing.T) {
	sum := sha256.Sum256(make([]byte, 4<<20))
	data, err := json.Marshal(port.CacheEntry{Key: key, Step: "build", Status: "passed", Files: []port.OutputFile{{Path: "dist/a.js", Digest: hex.EncodeToString(sum[:]), Mode: 0o644}}})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := newPair(t, "", nil)
	body := gzipTar(t, []remote.Member{{Name: ".shinsoku/entry.json", Mode: 0o644, Data: data}, {Name: "dist/a.js", Mode: 0o644, Data: make([]byte, 4<<20)}})
	if err := c.Put(t.Context(), remote.Hash(key), body, 1); err != nil {
		t.Fatal(err)
	}
	f := newTier(t, c, true, false)
	f.tier.Limit = 1 << 20
	if _, hit, err := f.tier.Get(key); hit || err != nil || !strings.Contains(f.tier.Drain(), "size limit") {
		t.Fatalf("hit %v err %v", hit, err)
	}
	if _, hit, _ := f.local.Get(key); hit {
		t.Fatal("an artifact over the limit must leave no local entry")
	}
	g := newTier(t, c, true, false)
	if _, hit, err := g.tier.Get(key); !hit || err != nil {
		t.Fatalf("the same gzip artifact within the default limit: %v %v %s", hit, err, g.tier.Drain())
	}
}

func TestARemoteDownloadIsUnpackedUnderScratchAndLeavesNothingThere(t *testing.T) {
	c, _ := newPair(t, "", nil)
	a := newTier(t, c, false, true)
	store(t, a, "built")
	b := newTier(t, c, true, false)
	b.tier.Scratch = filepath.Join(t.TempDir(), "cache", ".remote")
	got, hit, err := b.tier.Get(key)
	if err != nil || !hit || got.Version != port.CacheEntryVersion {
		t.Fatalf("hit %v err %v %+v %s", hit, err, got, b.tier.Drain())
	}
	entries, err := os.ReadDir(b.tier.Scratch)
	if err != nil || len(entries) != 0 {
		t.Fatalf("scratch left %v: %v", entries, err)
	}
}
