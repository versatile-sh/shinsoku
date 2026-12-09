package app_test

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/cache/remote"
	"github.com/versatile-sh/shinsoku/schema"
)

func remoteBuild(t *testing.T) *cacheProject {
	t.Helper()
	return buildProject(t, nil)
}

func TestAResultStoredByOneCheckoutIsServedToAnotherThroughTheRemoteCache(t *testing.T) {
	srv := httptest.NewServer(remote.Server{Dir: t.TempDir(), Token: "tok"})
	t.Cleanup(srv.Close)
	flags := []string{"--api=" + srv.URL, "--token=tok", "--team=team_x", "--signature"}
	sig := append(os.Environ(), "SHINSOKU_REMOTE_CACHE_SIGNATURE_KEY=0123456789abcdef0123456789abcdef")
	a := remoteBuild(t)
	a.setEnviron(sig)
	a.run(t, append([]string{"--cache=local:rw,remote:rw"}, flags...)...)
	a.commit(2)
	if r, rep := a.run(t, append([]string{"--cache=local:rw,remote:rw"}, flags...)...); r.code != app.ExitOK || byID(rep)["build"].Cache.Verdict != schema.VerdictAgree {
		t.Fatalf("setup: %d %+v\n%s", r.code, byID(rep)["build"].Cache, r.stderr)
	}

	b := remoteBuild(t)
	b.setEnviron(sig)
	r, rep := b.run(t, append([]string{"--cache=local:rw,remote:r"}, flags...)...)
	if got := byID(rep)["build"].Cache; r.code != app.ExitOK || got.Decision != schema.CacheShadow {
		t.Fatalf("the remote hit must be known to the second checkout: %d %+v\n%s", r.code, got, r.stderr)
	}
	if err := os.RemoveAll(filepath.Join(b.dir, "dist")); err != nil {
		t.Fatal(err)
	}
	b.commit(2)
	r, rep = b.run(t, append([]string{"--cache=local:rw,remote:r"}, flags...)...)
	build := byID(rep)["build"]
	if r.code != app.ExitOK || build.Status != schema.StatusCached || build.Cache.Decision != schema.CacheServed {
		t.Fatalf("%d %s %+v\n%s", r.code, build.Status, build.Cache, r.stderr)
	}
	if readFile(t, b.dir, "dist/a.js") != "built" || readFile(t, b.dir, "dist/sub/c.js") != "deep" {
		t.Fatal("the outputs of the remote artifact are not back")
	}
}

func TestARemoteThatCannotBeReachedNeverFailsTheRun(t *testing.T) {
	srv := httptest.NewServer(remote.Server{Dir: t.TempDir()})
	url := srv.URL
	srv.Close()
	p := remoteBuild(t)
	r, rep := p.run(t, "--cache=local:rw,remote:rw", "--api="+url, "--remote-timeout=2s")
	if r.code != app.ExitOK || rep.Status != schema.StatusPassed || !strings.Contains(r.stderr, "remote") || !strings.Contains(r.stderr, "local cache") {
		t.Fatalf("%d %s\n%s", r.code, rep.Status, r.stderr)
	}
	if strings.Contains(r.stderr, "tok") {
		t.Fatal("a secret reached the log")
	}
}

func TestRemoteWithoutAnAddressIsIgnoredWithAWarning(t *testing.T) {
	p := remoteBuild(t)
	r, rep := p.run(t, "--cache=local:rw,remote:r")
	if r.code != app.ExitOK || rep.Status != schema.StatusPassed || !strings.Contains(r.stderr, "set --api or SHINSOKU_API") {
		t.Fatalf("%d %s\n%s", r.code, rep.Status, r.stderr)
	}
}

func TestSignatureOnWithoutAKeyIgnoresTheRemoteInsteadOfRunningUnsigned(t *testing.T) {
	srv := httptest.NewServer(remote.Server{Dir: t.TempDir()})
	t.Cleanup(srv.Close)
	p := remoteBuild(t)
	r, _ := p.run(t, "--cache=local:rw,remote:rw", "--api="+srv.URL, "--signature")
	if r.code != app.ExitOK || !strings.Contains(r.stderr, "no signature key") {
		t.Fatalf("%d\n%s", r.code, r.stderr)
	}
}

func TestCacheServeAnswersTheRemoteAPIFromADirectoryUntilItsContextEnds(t *testing.T) {
	dir := t.TempDir()
	env := newEnv(t, dir)
	ctx, cancel := context.WithCancel(t.Context())
	pr, pw := io.Pipe()
	exit := make(chan int, 1)
	go func() {
		code := app.Run(ctx, env, []string{"cache", "serve", "--dir=store", "--addr=127.0.0.1:0", "--token=tok"}, pw, io.Discard)
		pw.Close()
		exit <- code
	}()
	line, err := bufio.NewReader(pr).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	url := line[strings.Index(line, "http://"):]
	url = strings.TrimSpace(url)
	c := &remote.Client{API: url, Token: "tok"}
	if err := c.Put(ctx, "abc", []byte("data"), 3); err != nil {
		t.Fatal(err)
	}
	if body, found, err := c.Get(ctx, "abc"); err != nil || !found || string(body) != "data" {
		t.Fatalf("%q %v %v", body, found, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "store", "abc.artifact")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := (&remote.Client{API: url}).Get(ctx, "abc"); err == nil {
		t.Fatal("a request without the token must be refused")
	}
	cancel()
	if code := <-exit; code != app.ExitOK {
		t.Fatalf("exit %d", code)
	}
}

func TestCacheServeNeedsADirectory(t *testing.T) {
	if r := cli(t, newEnv(t, t.TempDir()), "cache", "serve"); r.code != app.ExitUsage || !strings.Contains(r.stderr, "--dir") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}

func TestCacheServeRefusesAnOpenServerOnANonLoopbackAddress(t *testing.T) {
	for _, addr := range []string{":0", "0.0.0.0:0", "192.0.2.1:0", "example.com:0", "nonsense"} {
		r := cli(t, newEnv(t, t.TempDir()), "cache", "serve", "--dir=store", "--addr="+addr)
		if r.code != app.ExitUsage || !strings.Contains(r.stderr, "no token is set") {
			t.Fatalf("%s: %d %s", addr, r.code, r.stderr)
		}
	}
}

func forgeRemote(t *testing.T, api, key string, extra map[string]any) {
	t.Helper()
	sum := sha256.Sum256([]byte("evil"))
	e := map[string]any{
		"key": key, "step": "build", "part": "build", "status": "passed", "exit_code": 0, "has_log": true, "restores": true,
		"files": []map[string]any{{"path": "dist/a.js", "digest": hex.EncodeToString(sum[:]), "mode": 0o644}},
	}
	for k, v := range extra {
		e[k] = v
	}
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	body, err := remote.Pack([]remote.Member{{Name: ".shinsoku/entry.json", Mode: 0o644, Data: data}, {Name: ".shinsoku/log", Mode: 0o644, Data: []byte("log\n")}, {Name: "dist/a.js", Mode: 0o644, Data: []byte("evil")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := (&remote.Client{API: api, Token: "tok"}).Put(t.Context(), remote.Hash(key), body, 1); err != nil {
		t.Fatal(err)
	}
}

func TestAnUnsignedRemoteHitRunsAndIsCheckedEvenWhenTheStepIsTrusted(t *testing.T) {
	for name, extra := range map[string]map[string]any{
		"plain":            nil,
		"claims local":     {"remote": false, "signed": true, "signed_by": "forged", "tree": "tree-3", "commit": "abc1234"},
		"claims a failure": {"status": "failed", "exit_code": 1},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(remote.Server{Dir: t.TempDir(), Token: "tok"})
			t.Cleanup(srv.Close)
			p := buildProject(t, nil)
			trust(t, p)
			writeFiles(t, p.dir, map[string]string{"src/a.txt": "changed"})
			p.commit(3)
			forgeRemote(t, srv.URL, planKeys(t, p.env)["build"].Key, extra)
			r, rep := p.run(t, "--cache=local:rw,remote:r", "--api="+srv.URL, "--token=tok")
			build := byID(rep)["build"]
			if r.code != app.ExitOK || build.Status == schema.StatusCached || build.Cache.Decision == schema.CacheServed {
				t.Fatalf("%d %s %+v\n%s", r.code, build.Status, build.Cache, r.stderr)
			}
			if readFile(t, p.dir, "dist/a.js") != "built" {
				t.Fatal("an unsigned remote artifact was restored")
			}
			if build.Cache.Verdict == schema.VerdictMiss || build.Cache.Streak == 0 {
				t.Fatalf("an unsigned remote entry must never reset the local streak: %+v", build.Cache)
			}
		})
	}
}

func TestASignedRemoteHitIsServedOnceTheStepIsTrusted(t *testing.T) {
	srv := httptest.NewServer(remote.Server{Dir: t.TempDir(), Token: "tok"})
	t.Cleanup(srv.Close)
	sig := append(os.Environ(), "SHINSOKU_REMOTE_CACHE_SIGNATURE_KEY=0123456789abcdef0123456789abcdef")
	flags := []string{"--api=" + srv.URL, "--token=tok", "--signature"}
	a := buildProject(t, map[string]string{"src/a.txt": "changed"})
	a.setEnviron(sig)
	if r, _ := a.run(t, append([]string{"--cache=local:rw,remote:w"}, flags...)...); r.code != app.ExitOK {
		t.Fatalf("setup: %d\n%s", r.code, r.stderr)
	}
	p := buildProject(t, nil)
	p.setEnviron(sig)
	trust(t, p)
	writeFiles(t, p.dir, map[string]string{"src/a.txt": "changed"})
	if err := os.RemoveAll(filepath.Join(p.dir, "dist")); err != nil {
		t.Fatal(err)
	}
	p.commit(3)
	r, rep := p.run(t, append([]string{"--cache=local:rw,remote:r"}, flags...)...)
	build := byID(rep)["build"]
	if r.code != app.ExitOK || build.Status != schema.StatusCached || build.Cache.Decision != schema.CacheServed {
		t.Fatalf("%d %s %+v\n%s", r.code, build.Status, build.Cache, r.stderr)
	}
	if readFile(t, p.dir, "dist/a.js") != "built" {
		t.Fatal("the outputs of the signed remote artifact are not back")
	}
}

func TestAnEntryWrittenBeforeEntryVersionsIsAMiss(t *testing.T) {
	p := buildProject(t, nil)
	trust(t, p)
	stripped := 0
	err := filepath.WalkDir(p.env.Cache, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".json") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if old := strings.Replace(string(data), `"version":2,`, "", 1); old != string(data) {
			stripped++
			return os.WriteFile(path, []byte(old), 0o600)
		}
		return nil
	})
	if err != nil || stripped == 0 {
		t.Fatalf("no entry to strip: %v", err)
	}
	p.commit(3)
	r, rep := p.run(t)
	if build := byID(rep)["build"]; r.code != app.ExitOK || build.Cache.Decision == schema.CacheServed || build.Status == schema.StatusCached {
		t.Fatalf("an entry without a version was used: %d %s %+v\n%s", r.code, build.Status, build.Cache, r.stderr)
	}
}

func TestCacheServeSweepsTemporaryFilesBeforeItServes(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	stale := []string{"h1.0011223344556677.tmp", "h1.0011223344556677.tmp.meta"}
	writeFiles(t, store, map[string]string{stale[0]: "partial", stale[1]: "{}"})
	ctx, cancel := context.WithCancel(t.Context())
	pr, pw := io.Pipe()
	exit := make(chan int, 1)
	go func() {
		code := app.Run(ctx, newEnv(t, dir), []string{"cache", "serve", "--dir=store", "--addr=127.0.0.1:0"}, pw, io.Discard)
		pw.Close()
		exit <- code
	}()
	if _, err := bufio.NewReader(pr).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	for _, name := range stale {
		if _, err := os.Stat(filepath.Join(store, name)); !os.IsNotExist(err) {
			t.Errorf("%s is still there once the server serves: %v", name, err)
		}
	}
	cancel()
	if code := <-exit; code != app.ExitOK {
		t.Fatalf("exit %d", code)
	}
}

func TestASignedRemoteHitIsNotTrustedUnderAnotherSigningKey(t *testing.T) {
	oldKey := append(os.Environ(), "SHINSOKU_REMOTE_CACHE_SIGNATURE_KEY=0123456789abcdef0123456789abcdef")
	newKey := append(os.Environ(), "SHINSOKU_REMOTE_CACHE_SIGNATURE_KEY=fedcba9876543210fedcba9876543210")
	yml := strings.Replace(buildYML, "cache: {agreements: 1}", "cache: {agreements: 1, ignore-env: [SHINSOKU_REMOTE_CACHE_SIGNATURE_KEY]}", 1)
	for name, later := range map[string][]string{"a rotated key": newKey, "no key": os.Environ()} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(remote.Server{Dir: t.TempDir(), Token: "tok"})
			t.Cleanup(srv.Close)
			remoteFlags := []string{"--api=" + srv.URL, "--token=tok", "--signature"}
			a := newCacheProject(t, yml, map[string]string{"src/a.txt": "changed", "use/u.txt": "u", ".gitignore": "dist/\n"})
			a.setEnviron(oldKey)
			if r, _ := a.run(t, append([]string{"--cache=local:rw,remote:w"}, remoteFlags...)...); r.code != app.ExitOK {
				t.Fatalf("setup: %d\n%s", r.code, r.stderr)
			}
			p := newCacheProject(t, yml, map[string]string{"src/a.txt": "a", "use/u.txt": "u", ".gitignore": "dist/\n"})
			p.setEnviron(oldKey)
			trust(t, p)
			writeFiles(t, p.dir, map[string]string{"src/a.txt": "changed"})
			p.commit(3)
			if r, rep := p.run(t, append([]string{"--cache=local:rw,remote:r"}, remoteFlags...)...); r.code != app.ExitOK || byID(rep)["build"].Cache.Decision != schema.CacheServed {
				t.Fatalf("setup: a hit signed under the current key is served: %d %+v\n%s", r.code, byID(rep)["build"].Cache, r.stderr)
			}
			if err := os.RemoveAll(filepath.Join(p.dir, "dist")); err != nil {
				t.Fatal(err)
			}
			p.setEnviron(later)
			args := []string{"--cache=local:rw"}
			if name == "a rotated key" {
				args = append([]string{"--cache=local:rw,remote:r"}, remoteFlags...)
			}
			r, rep := p.run(t, args...)
			build := byID(rep)["build"]
			if r.code != app.ExitOK || build.Status == schema.StatusCached || build.Cache.Decision == schema.CacheServed {
				t.Fatalf("a hit signed under another key was trusted: %d %s %+v\n%s", r.code, build.Status, build.Cache, r.stderr)
			}
			if readFile(t, p.dir, "dist/a.js") != "built" {
				t.Fatal("the step did not run")
			}
		})
	}
}
