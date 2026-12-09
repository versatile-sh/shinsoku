package jsonfile_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/config/jsonfile"
	"github.com/versatile-sh/shinsoku/port"
)

func TestEveryRemoteCacheKeyIsRead(t *testing.T) {
	file := `{"remoteCache": {"enabled": true, "signature": true, "preflight": false, "timeout": 5, "uploadTimeout": 90,
		"apiUrl": "https://cache.test", "loginUrl": "https://login.test", "teamId": "team_1", "teamSlug": "acme"}, "tasks": {"b": {}}}`
	cfg, err := jsonfile.Parse("turbo.json", []byte(file))
	if err != nil {
		t.Fatal(err)
	}
	rc := cfg.Remote
	if rc == nil || !*rc.Enabled || !*rc.Signature || *rc.Preflight || rc.Timeout != 5*time.Second || rc.UploadTimeout != 90*time.Second ||
		rc.APIURL != "https://cache.test" || rc.LoginURL != "https://login.test" || rc.TeamID != "team_1" || rc.TeamSlug != "acme" {
		t.Fatalf("%+v", rc)
	}
	if len(cfg.Notices) != 1 || !strings.Contains(cfg.Notices[0], "loginUrl is ignored") {
		t.Fatalf("notices %q", cfg.Notices)
	}
	out, err := jsonfile.Encode(cfg)
	if err != nil {
		t.Fatal(err)
	}
	again, err := jsonfile.Parse("shinsoku.json", out)
	if err != nil || again.Remote == nil || again.Remote.UploadTimeout != rc.UploadTimeout || again.Remote.TeamSlug != "acme" || *again.Remote.Preflight {
		t.Fatalf("round trip %v %+v\n%s", err, again.Remote, out)
	}
}

func TestABadRemoteCacheKeyIsAnError(t *testing.T) {
	for file, want := range map[string]string{
		`{"remoteCache": {"enabled": "yes"}, "tasks": {"b": {}}}`:       "remoteCache enabled must be true or false",
		`{"remoteCache": {"timeout": -1}, "tasks": {"b": {}}}`:          "remoteCache timeout is -1",
		`{"remoteCache": {"apiUrl": "ftp://x"}, "tasks": {"b": {}}}`:    "is not an http or https URL",
		`{"remoteCache": {"token": "secret"}, "tasks": {"b": {}}}`:      `unknown key "token"`,
		`{"remoteCache": {"uploadTimeout": "60s"}, "tasks": {"b": {}}}`: "a whole number of seconds",
	} {
		_, err := jsonfile.Parse("turbo.json", []byte(file))
		if !errors.Is(err, port.ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", file, err, want)
		}
	}
}
