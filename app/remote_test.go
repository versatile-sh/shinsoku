package app_test

import (
	"bufio"
	"context"
	"io"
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
	flags := []string{"--api=" + srv.URL, "--token=tok", "--team=team_x"}
	a := remoteBuild(t)
	a.run(t, append([]string{"--cache=local:rw,remote:rw"}, flags...)...)
	a.commit(2)
	if r, rep := a.run(t, append([]string{"--cache=local:rw,remote:rw"}, flags...)...); r.code != app.ExitOK || byID(rep)["build"].Cache.Verdict != schema.VerdictAgree {
		t.Fatalf("setup: %d %+v\n%s", r.code, byID(rep)["build"].Cache, r.stderr)
	}

	b := remoteBuild(t)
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

func TestCacheServeRefusesALimitThatIsNotASize(t *testing.T) {
	for _, flag := range []string{"--max-upload=lots", "--max-store=0", "--max-store=-1mb"} {
		r := cli(t, newEnv(t, t.TempDir()), "cache", "serve", "--dir=store", flag)
		if r.code != app.ExitUsage || !strings.Contains(r.stderr, "a size such as") {
			t.Fatalf("%s: %d %s", flag, r.code, r.stderr)
		}
	}
}
