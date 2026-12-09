//go:build unix

package app_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/app"
)

func TestMicrofrontendsHelperApp(t *testing.T) {
	if os.Getenv("SHINSOKU_MFE_HELPER") != "1" {
		return
	}
	wd, _ := os.Getwd()
	name := filepath.Base(wd)
	ln, err := net.Listen("tcp", "127.0.0.1:"+os.Getenv("TURBO_MFE_PORT"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("MFE_PIDS"), name), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Fatal(http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, name+" "+r.URL.Path+" "+os.Getenv("TURBO_TASK_HAS_MFE_PROXY"))
	})))
}

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port
}

func mfeProject(t *testing.T) (string, []string, string, string) {
	t.Helper()
	web, docs, proxy := freePort(t), freePort(t), freePort(t)
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"package.json":           `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["apps/*"]}`,
		"package-lock.json":      `{"name":"root","lockfileVersion":3,"requires":true,"packages":{}}`,
		"apps/web/package.json":  `{"name":"web","version":"1.0.0","scripts":{"dev":"serve"}}`,
		"apps/docs/package.json": `{"name":"docs","version":"1.0.0","scripts":{"dev":"serve"}}`,
		"shinsoku.json":          `{"globalPassThroughEnv":["MFE_*","SHINSOKU_MFE_HELPER"],"tasks":{"dev":{"persistent":true,"cache":false}}}`,
		"apps/web/microfrontends.json": `{"applications":{` +
			`"web":{"development":{"local":"127.0.0.1:` + web + `"}},` +
			`"docs":{"routing":[{"paths":["/docs","/docs/:path*"]}],"development":{"local":"127.0.0.1:` + docs + `"}}},` +
			`"options":{"localProxyPort":` + proxy + `}}`,
	})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin, pids := t.TempDir(), t.TempDir()
	npm := "#!/bin/sh\ntouch \"$MFE_PIDS/started-$$\"\nexec \"$MFE_HELPER\" -test.run='^TestMicrofrontendsHelperApp$'\n"
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(npm), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, name := range []string{"web", "docs"} {
			if pid, ok := helperPID(pids, name); ok {
				if pgid, err := syscall.Getpgid(pid); err == nil {
					syscall.Kill(-pgid, syscall.SIGKILL)
				}
				syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	extra := []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "MFE_HELPER=" + exe, "SHINSOKU_MFE_HELPER=1", "MFE_PIDS=" + pids}
	return dir, extra, proxy, pids
}

func helperPID(dir, name string) (int, bool) {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(string(b))
	return pid, err == nil
}

func fetch(ctx context.Context, url string) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), err
}

func until(ctx context.Context, t *testing.T, what string, ok func() bool) {
	t.Helper()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for !ok() {
		select {
		case <-ctx.Done():
			t.Fatalf("gave up waiting until %s", what)
		case <-tick.C:
		}
	}
}

func TestRunRoutesTwoAppsBehindOneProxyAndStopsEverythingWithIt(t *testing.T) {
	dir, extra, proxy, pids := mfeProject(t)
	env := newEnv(t, dir, extra...)
	if r := cli(t, env, "microfrontends"); r.code != 0 || !strings.Contains(r.stdout, "docs  docs#dev  127.0.0.1:") || !strings.Contains(r.stdout, "web  web#dev") {
		t.Fatalf("routes: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	runCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var out, errOut bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- app.Run(runCtx, env, []string{"run", "dev", "--concurrency", "2", "--ui", "stream"}, &out, &errOut)
	}()
	wait, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	base := "http://127.0.0.1:" + proxy
	answers := func(path, want string) func() bool {
		return func() bool {
			code, body, err := fetch(wait, base+path)
			return err == nil && code == http.StatusOK && body == want
		}
	}
	until(wait, t, "the proxy routes / to web", answers("/", "web / true"))
	until(wait, t, "the proxy routes /docs/a to docs", answers("/docs/a", "docs /docs/a true"))
	if code, body, err := fetch(wait, base+"/docsx"); err != nil || body != "web /docsx true" {
		t.Fatalf("/docsx: %d %q %v", code, body, err)
	}
	docs, _ := helperPID(pids, "docs")
	group, err := syscall.Getpgid(docs)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(-group, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	until(wait, t, "a stopped docs answers 502, not web's page", func() bool {
		code, body, err := fetch(wait, base+"/docs/a")
		return err == nil && code == http.StatusBadGateway && !strings.HasPrefix(body, "web ")
	})
	cancel()
	if code := <-done; code == 0 {
		t.Fatalf("a cancelled run exits 0\n%s%s", out.String(), errOut.String())
	}
	web, _ := helperPID(pids, "web")
	until(wait, t, "the web application is gone", func() bool { return errors.Is(syscall.Kill(web, 0), syscall.ESRCH) })
	if conn, err := net.Dial("tcp", "127.0.0.1:"+proxy); err == nil {
		conn.Close()
		t.Fatal("the proxy still accepts after the run ended")
	}
	if !strings.Contains(errOut.String()+out.String(), "microfrontends proxy on http://localhost:"+proxy) {
		t.Fatalf("no proxy line\n%s%s", out.String(), errOut.String())
	}
}

func TestRunRefusesAProxyPortThatIsTakenBeforeAnythingStarts(t *testing.T) {
	dir, extra, proxy, pids := mfeProject(t)
	ln, err := net.Listen("tcp", "127.0.0.1:"+proxy)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	r := cli(t, newEnv(t, dir, extra...), "run", "dev", "--concurrency", "2", "--ui", "stream")
	if r.code != app.ExitUsage || !strings.Contains(r.stderr, "cannot listen on port "+proxy) {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if entries, _ := os.ReadDir(pids); len(entries) > 0 {
		t.Fatalf("%d application commands started", len(entries))
	}
}

func brokenMFEProject(t *testing.T) (string, []string) {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"package.json":            `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["apps/*"]}`,
		"package-lock.json":       `{"name":"root","lockfileVersion":3,"requires":true,"packages":{}}`,
		"apps/web/package.json":   `{"name":"web","version":"1.0.0","scripts":{"dev":"x","storybook":"x"}}`,
		"apps/other/package.json": `{"name":"other","version":"1.0.0","scripts":{"dev":"x"}}`,
		"shinsoku.json":           `{"globalPassThroughEnv":["RAN"],"tasks":{"dev":{"persistent":true,"cache":false},"storybook":{"persistent":true,"cache":false}}}`,
		"apps/web/microfrontends.json": `{"applications":{"web":{"development":{"local":3000}},` +
			`"marketing-site":{"routing":[{"paths":["/m/:x?"]}],"development":{"local":3001}}}}`,
	})
	bin, ran := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte("#!/bin/sh\ntouch \"$RAN/$(basename \"$PWD\")-$2\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "RAN=" + ran}
}

func TestABrokenMicrofrontendsFileOnlyStopsTheRunsItConcerns(t *testing.T) {
	dir, extra := brokenMFEProject(t)
	env := newEnv(t, dir, extra...)
	for _, args := range [][]string{{"run", "storybook"}, {"run", "dev", "--filter", "other"}} {
		r := cli(t, env, append(args, "--ui", "stream", "--concurrency", "2")...)
		if r.code != app.ExitOK || !strings.Contains(r.stderr, "microfrontends ignored") {
			t.Fatalf("%v: %d\n%s%s", args, r.code, r.stdout, r.stderr)
		}
	}
	r := cli(t, env, "run", "dev", "--ui", "stream", "--concurrency", "2")
	if r.code != app.ExitUsage || !strings.Contains(r.stderr, "/m/:x?") {
		t.Fatalf("run dev: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	ran, _ := os.ReadDir(strings.TrimPrefix(extra[1], "RAN="))
	for _, e := range ran {
		if e.Name() == "web-dev" {
			t.Fatal("web#dev started although its microfrontends file is refused")
		}
	}
}
