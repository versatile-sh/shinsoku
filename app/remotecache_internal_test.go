package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/port"
)

func on(b bool) *bool { return &b }

func TestTheRemoteCacheKeysReachTheClientBelowFlagsAndVariables(t *testing.T) {
	rc := &port.RemoteCache{Signature: on(true), Preflight: on(true), Timeout: 7 * time.Second, UploadTimeout: 9 * time.Second, APIURL: "https://file.test", TeamSlug: "acme"}
	env := Env{Environ: []string{"SHINSOKU_REMOTE_CACHE_SIGNATURE_KEY=k"}, Config: t.TempDir(), Dir: t.TempDir()}
	o := runOptions{sources: cache.Sources{Remote: cache.Access{Read: true}}}
	c := o.withRemote(env, rc, &strings.Builder{}).remote
	if c == nil || c.API != "https://file.test" || c.Team != "acme" || !c.Preflight || c.Timeout != 7*time.Second || c.UploadTimeout != 9*time.Second || string(c.SignKey) != "k" {
		t.Fatalf("client %+v", c)
	}
	rc.TeamID = "team_1"
	o = runOptions{sources: cache.Sources{Remote: cache.Access{Read: true}}, api: "https://flag.test", remoteWait: time.Second, explicit: map[string]bool{"preflight": true}, env: envRest{uploadWait: 2 * time.Second}}
	env.Environ = append(env.Environ, "TURBO_TEAM=env")
	c = o.withRemote(env, rc, &strings.Builder{}).remote
	if c.API != "https://flag.test" || c.Team != "env" || c.Preflight || c.Timeout != time.Second || c.UploadTimeout != 2*time.Second {
		t.Fatalf("flags and variables must win: %+v", c)
	}
}

func TestRemoteCacheEnabledFalseTurnsTheLinkedRemoteOffUnlessCacheAsks(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".shinsoku"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, linkFile), []byte(`{"api":"https://link.test","team":"team_l"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := Env{Config: t.TempDir(), Dir: dir}
	linked := runOptions{sources: cache.DefaultSources}
	if c := linked.withRemote(env, nil, &strings.Builder{}).remote; c == nil || c.API != "https://link.test" || c.Team != "team_l" {
		t.Fatalf("a linked run uses the remote: %+v", c)
	}
	off := &port.RemoteCache{Enabled: on(false)}
	if c := linked.withRemote(env, off, &strings.Builder{}).remote; c != nil {
		t.Fatalf("enabled false keeps the remote: %+v", c)
	}
	asked := runOptions{sources: cache.Sources{Remote: cache.Access{Read: true}}, explicit: map[string]bool{"cache": true}}
	if c := asked.withRemote(env, off, &strings.Builder{}).remote; c == nil {
		t.Fatal("--cache naming remote wins over enabled false")
	}
}

func TestAStoredTokenGoesOnlyToItsAPI(t *testing.T) {
	env := Env{Config: t.TempDir(), Dir: t.TempDir()}
	path, err := env.credentialsPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := saveCredentials(path, credentials{Tokens: map[string]string{"https://a.test": "tok-a"}}); err != nil {
		t.Fatal(err)
	}
	o := runOptions{sources: cache.Sources{Remote: cache.Access{Read: true}}, api: "https://a.test/"}
	if c := o.withRemote(env, nil, &strings.Builder{}).remote; c.Token != "tok-a" {
		t.Fatalf("token %q", c.Token)
	}
	o.api = "https://b.test"
	if c := o.withRemote(env, nil, &strings.Builder{}).remote; c.Token != "" {
		t.Fatal("the token of one API went to another")
	}
}
