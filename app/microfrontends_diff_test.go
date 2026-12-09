//go:build turbodiff && unix

package app_test

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/app"
)

const mfeServer = `const fs = require('fs');
fs.writeFileSync(process.env.MFE_PIDS + '/' + process.argv[2], String(process.pid));
require('http').createServer((q, r) => r.end(process.argv[2])).listen(+process.env.TURBO_MFE_PORT, '127.0.0.1');
`

var mfePaths = []string{"/", "/docs", "/docs/", "/docs/a/b", "/docsx", "/DOCS", "/Docs/a", "/docs%2Fa", "/%64ocs", "//docs", "/docs//a",
	"/blog", "/blog/", "/blog/a", "/blog/a/", "/blog/a/b", "/b", "/b/x/y", "/docs?x=1"}

func mfeTurboFixture(t *testing.T, proxy string) (string, string) {
	t.Helper()
	files := map[string]string{
		"package.json":      `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["apps/*"]}`,
		"package-lock.json": `{"name":"root","lockfileVersion":3,"requires":true,"packages":{}}`,
		"turbo.json":        `{"globalPassThroughEnv":["MFE_PIDS"],"tasks":{"dev":{"persistent":true,"cache":false}}}`,
		"apps/web/microfrontends.json": `{"applications":{` +
			`"web":{"development":{"local":` + devPort(t) + `}},` +
			`"docs":{"routing":[{"paths":["/docs","/docs/:path*"]}],"development":{"local":` + devPort(t) + `}},` +
			`"blog":{"routing":[{"paths":["/blog/:slug","/b/:x+"]}],"development":{"local":` + devPort(t) + `}}},` +
			`"options":{"localProxyPort":` + proxy + `}}`,
	}
	for _, a := range []string{"web", "docs", "blog"} {
		files["apps/"+a+"/package.json"] = `{"name":"` + a + `","version":"1.0.0","scripts":{"dev":"node server.js ` + a + `"}}`
		files["apps/"+a+"/server.js"] = mfeServer
	}
	dir := t.TempDir()
	writeFiles(t, dir, files)
	git(t, dir, "init", "-q")
	pids := t.TempDir()
	t.Cleanup(func() { killPIDs(pids) })
	return dir, pids
}

var lastDevPort = 3000 + os.Getpid()%5000

func devPort(t *testing.T) string {
	t.Helper()
	for lastDevPort < 9999 {
		lastDevPort++
		p := lastDevPort
		if ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p)); err == nil {
			ln.Close()
			return strconv.Itoa(p)
		}
	}
	t.Fatal("no free port from 3000 to 9999, the range Turborepo accepts for an application")
	return ""
}

func killPIDs(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if pid, ok := helperPID(dir, e.Name()); ok {
			if pgid, err := syscall.Getpgid(pid); err == nil {
				syscall.Kill(-pgid, syscall.SIGKILL)
			}
			syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

func routingTable(ctx context.Context, t *testing.T, proxy string) map[string]string {
	t.Helper()
	base := "http://127.0.0.1:" + proxy
	for _, a := range []string{"/", "/docs", "/blog/a"} {
		until(ctx, t, "the proxy answers "+a, func() bool {
			code, _, err := fetch(ctx, base+a)
			return err == nil && code == http.StatusOK
		})
	}
	out := map[string]string{}
	for _, p := range mfePaths {
		code, body, err := fetch(ctx, base+p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if code != http.StatusOK {
			body = http.StatusText(code)
		}
		out[p] = body
	}
	return out
}

func TestMicrofrontendsRoutingMatchesTurborepo(t *testing.T) {
	wait, stop := context.WithTimeout(t.Context(), 90*time.Second)
	defer stop()

	proxy := freePort(t)
	theirsDir, theirPIDs := mfeTurboFixture(t, proxy)
	cmd := turboCommand("run", "dev", "--ui=stream")
	cmd.Dir = theirsDir
	cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1", "MFE_PIDS="+theirPIDs)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var turboOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &turboOut, &turboOut
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		cmd.Wait()
		if t.Failed() {
			t.Logf("turbo:\n%s", turboOut.String())
		}
	})
	theirs := routingTable(wait, t, proxy)
	syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	cmd.Wait()
	killPIDs(theirPIDs)

	proxy = freePort(t)
	oursDir, ourPIDs := mfeTurboFixture(t, proxy)
	env := newEnv(t, oursDir, "MFE_PIDS="+ourPIDs)
	runCtx, cancel := context.WithCancel(wait)
	defer cancel()
	var out, errOut bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- app.Run(runCtx, env, []string{"run", "dev", "--concurrency", "3", "--ui", "stream"}, &out, &errOut)
	}()
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("shinsoku:\n%s%s", out.String(), errOut.String())
		}
	})
	ours := routingTable(wait, t, proxy)
	cancel()
	<-done

	for _, p := range mfePaths {
		if ours[p] != theirs[p] {
			t.Errorf("%s: shinsoku routes to %q, turbo to %q", p, ours[p], theirs[p])
		}
	}
}
