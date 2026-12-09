package app_test

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/cache/remote"
	"github.com/versatile-sh/shinsoku/schema"
)

const loginToken = "s3cret-login-token-0123456789"

type authLog struct {
	mu   sync.Mutex
	seen []string
}

func (l *authLog) bearers() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.seen...)
}

func loginServer(t *testing.T) (*httptest.Server, *authLog) {
	t.Helper()
	log := &authLog{}
	inner := remote.Server{Dir: t.TempDir(), Token: loginToken}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.mu.Lock()
		log.seen = append(log.seen, r.Header.Get("Authorization"))
		log.mu.Unlock()
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, log
}

func noSecretUnder(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.Contains(string(data), loginToken) {
				t.Errorf("the token is written to %s", path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestLoginLinkRunUnlinkLogoutRoundTripAgainstTheServer(t *testing.T) {
	srv, log := loginServer(t)
	p := remoteBuild(t)
	p.setEnviron(withoutTokens(p.env.Environ))
	p.env.Stdin = strings.NewReader(loginToken + "\n")
	login := cli(t, p.env, "login", "--manual", "--api="+srv.URL+"/")
	if login.code != app.ExitOK || !strings.Contains(login.stdout, "logged in to "+srv.URL) {
		t.Fatalf("login: %d %s %s", login.code, login.stdout, login.stderr)
	}
	auth := filepath.Join(p.env.Config, "auth.json")
	info, err := os.Stat(auth)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("auth.json has mode %#o", info.Mode().Perm())
	}
	link := cli(t, p.env, "link", "--api="+srv.URL, "--scope=team_x", "--yes")
	if link.code != app.ExitOK {
		t.Fatalf("link: %d %s", link.code, link.stderr)
	}
	r, rep := p.run(t)
	if r.code != app.ExitOK || rep.Status != schema.StatusPassed {
		t.Fatalf("run: %d %s\n%s", r.code, rep.Status, r.stderr)
	}
	used := false
	for _, b := range log.bearers() {
		used = used || b == "Bearer "+loginToken
	}
	if !used {
		t.Fatalf("the linked run never sent the stored token: %q", log.bearers())
	}
	for _, out := range []string{login.stdout, login.stderr, link.stdout, link.stderr, r.stdout, r.stderr} {
		if strings.Contains(out, loginToken) {
			t.Fatalf("the token is printed: %s", out)
		}
	}
	noSecretUnder(t, p.dir, p.env.Cache, p.env.Temp)
	if u := cli(t, p.env, "unlink"); u.code != app.ExitOK || !strings.Contains(u.stdout, "unlinked") {
		t.Fatalf("unlink: %d %s", u.code, u.stdout)
	}
	if _, err := os.Stat(filepath.Join(p.dir, ".shinsoku", "remote.json")); !os.IsNotExist(err) {
		t.Fatalf("the link stays: %v", err)
	}
	before := len(log.bearers())
	if r, _ := p.run(t); r.code != app.ExitOK || len(log.bearers()) != before {
		t.Fatalf("an unlinked run still used the remote: %d", r.code)
	}
	if out := cli(t, p.env, "logout", "--api="+srv.URL); out.code != app.ExitOK || !strings.Contains(out.stdout, "logged out of "+srv.URL) {
		t.Fatalf("logout: %d %s", out.code, out.stdout)
	}
	if _, err := os.Stat(auth); !os.IsNotExist(err) {
		t.Fatalf("the last logout keeps auth.json: %v", err)
	}
}

func TestLoginRefusesATokenTheServerRejectsAndStoresNothing(t *testing.T) {
	srv, _ := loginServer(t)
	env := newEnv(t, t.TempDir())
	env.Stdin = strings.NewReader("wrong-token\n")
	r := cli(t, env, "login", "--api="+srv.URL)
	if r.code == app.ExitOK || !strings.Contains(r.stderr, "nothing was stored") || strings.Contains(r.stderr, "wrong-token") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(env.Config, "auth.json")); !os.IsNotExist(err) {
		t.Fatalf("a refused token was stored: %v", err)
	}
}

func TestLoginReadsTheTokenHeadlessFromTheVariable(t *testing.T) {
	srv, _ := loginServer(t)
	env := newEnv(t, t.TempDir(), "SHINSOKU_TOKEN="+loginToken)
	env.Stdin = strings.NewReader("")
	if r := cli(t, env, "login", "--api="+srv.URL); r.code != app.ExitOK || strings.Contains(r.stdout+r.stderr, loginToken) {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
	}
}

func TestLoginWithoutATokenIsAUsageError(t *testing.T) {
	env := newEnv(t, t.TempDir())
	env.Stdin = strings.NewReader("")
	env.Environ = withoutTokens(env.Environ)
	if r := cli(t, env, "login", "--api=https://cache.example.invalid"); r.code != app.ExitUsage || !strings.Contains(r.stderr, "token") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}

func TestLoginRefusesAPlainHTTPAPIThatIsNotLoopbackAndSSO(t *testing.T) {
	env := newEnv(t, t.TempDir())
	env.Stdin = strings.NewReader(loginToken + "\n")
	if r := cli(t, env, "login", "--api=http://cache.example.invalid"); r.code == app.ExitOK || strings.Contains(r.stderr, loginToken) {
		t.Fatalf("plain http: %d %s", r.code, r.stderr)
	}
	if r := cli(t, env, "login", "--sso-team=acme"); r.code != app.ExitUsage || !strings.Contains(r.stderr, "no login service") {
		t.Fatalf("sso: %d %s", r.code, r.stderr)
	}
}

func TestLinkAsksAndRefusesWithoutATerminalOrYes(t *testing.T) {
	env := newEnv(t, t.TempDir())
	env.Stdin = strings.NewReader("y\n")
	if r := cli(t, env, "link", "--api=https://cache.example.invalid", "--scope=team_x"); r.code != app.ExitUsage || !strings.Contains(r.stderr, "--yes") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(env.Dir, ".shinsoku", "remote.json")); !os.IsNotExist(err) {
		t.Fatalf("link wrote without asking: %v", err)
	}
}

func TestAStoredTokenOthersCanReadIsNotUsed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps the token private with an ACL, not mode bits")
	}
	srv, log := loginServer(t)
	p := remoteBuild(t)
	p.setEnviron(withoutTokens(p.env.Environ))
	p.env.Stdin = strings.NewReader(loginToken + "\n")
	if r := cli(t, p.env, "login", "--api="+srv.URL); r.code != app.ExitOK {
		t.Fatalf("login: %d %s", r.code, r.stderr)
	}
	if err := os.Chmod(filepath.Join(p.env.Config, "auth.json"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, _ := p.run(t, "--cache=local:rw,remote:rw", "--api="+srv.URL)
	if r.code != app.ExitOK || !strings.Contains(r.stderr, "chmod 600") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	for _, b := range log.bearers()[1:] {
		if b != "" {
			t.Fatalf("a token readable by others was sent: %q", b)
		}
	}
}

func withoutTokens(environ []string) []string {
	var out []string
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if name != "SHINSOKU_TOKEN" && name != "TURBO_TOKEN" && name != "SHINSOKU_API" && name != "TURBO_API" {
			out = append(out, kv)
		}
	}
	return out
}
