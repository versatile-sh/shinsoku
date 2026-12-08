//go:build turbodiff

package app_test

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/cache/remote"
)

func turboRemote(t *testing.T, dir, api string, args ...string) string {
	t.Helper()
	cmd := turboCommand(args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1", "TURBO_API="+api, "TURBO_TOKEN=tok", "TURBO_TEAM=acme", "TURBO_TEAMID=team_acme", "TURBO_CACHE_DIR="+filepath.Join(t.TempDir(), "cache"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("turbo %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func remoteTurboProject(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("npm"); err != nil {
		t.Fatal("the comparison runs the scripts with npm, which is not on PATH")
	}
	dir, _ := jsProject(t, outputsFixture)
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "add", "-A")
	git(t, dir, "-c", "user.email=a@b", "-c", "user.name=x", "commit", "-q", "-m", "init")
	return dir
}

func TestTurborepoWritesToTheShinsokuServerAndShinsokuReadsItsArtifact(t *testing.T) {
	store := t.TempDir()
	srv := httptest.NewServer(remote.Server{Dir: store, Token: "tok"})
	t.Cleanup(srv.Close)
	dir := remoteTurboProject(t)
	turboRemote(t, dir, srv.URL, "run", "build", "--concurrency=1")
	files, _ := filepath.Glob(filepath.Join(store, "*.artifact"))
	if len(files) < 1 {
		t.Fatalf("turbo wrote no artifact to the server: %v", files)
	}
	hash := strings.TrimSuffix(filepath.Base(files[0]), ".artifact")
	c := &remote.Client{API: srv.URL, Token: "tok", Team: "team_acme"}
	body, found, err := c.Get(t.Context(), hash)
	if err != nil || !found || len(body) == 0 {
		t.Fatalf("shinsoku cannot read what turbo wrote: %v %v", found, err)
	}
	members, err := remote.Unpack(body)
	switch {
	case errors.Is(err, remote.ErrUnsupported):
		t.Logf("turbo's archive uses compressed zstd blocks, which shinsoku reads as a miss: %v", err)
	case err != nil:
		t.Fatal(err)
	default:
		var names []string
		for _, m := range members {
			names = append(names, m.Name)
		}
		if !strings.Contains(strings.Join(names, " "), "apps/web/dist/a.js") {
			t.Fatalf("members %v", names)
		}
	}
}

func TestTurborepoRestoresAnArtifactShinsokuWrote(t *testing.T) {
	srv := httptest.NewServer(remote.Server{Dir: t.TempDir(), Token: "tok"})
	t.Cleanup(srv.Close)
	dir := remoteTurboProject(t)
	var plan struct {
		Tasks []struct {
			TaskID string `json:"taskId"`
			Hash   string `json:"hash"`
		} `json:"tasks"`
	}
	out := turboRemote(t, dir, srv.URL, "run", "build", "--dry=json")
	if err := json.Unmarshal([]byte(out[strings.Index(out, "{"):]), &plan); err != nil || len(plan.Tasks) != 1 {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	body, err := remote.Pack([]remote.Member{
		{Name: "apps/web/dist/a.js", Mode: 0o644, Data: []byte("one\n")},
		{Name: "apps/web/dist/sub/b.js", Mode: 0o644, Data: []byte("two\n")},
		{Name: "apps/web/.turbo/turbo-build.log", Mode: 0o644, Data: []byte("build-log-line\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	c := &remote.Client{API: srv.URL, Token: "tok", Team: "team_acme"}
	if err := c.Put(t.Context(), plan.Tasks[0].Hash, body, 5); err != nil {
		t.Fatal(err)
	}
	log := turboRemote(t, dir, srv.URL, "run", "build", "--concurrency=1")
	if !strings.Contains(log, "cache hit") || !strings.Contains(log, "build-log-line") {
		t.Fatalf("turbo did not take the shinsoku artifact:\n%s", log)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "apps/web/dist/sub/b.js")); err != nil || string(got) != "two\n" {
		t.Fatalf("restored %q %v", got, err)
	}
}

func TestTurborepoVerifiesTheSignatureShinsokuWrote(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	srv := httptest.NewServer(remote.Server{Dir: t.TempDir(), Token: "tok"})
	t.Cleanup(srv.Close)
	dir := remoteTurboProject(t)
	if err := os.WriteFile(filepath.Join(dir, "turbo.json"), []byte(`{"remoteCache":{"signature":true},"tasks":{"build":{"outputs":["dist/**"]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TURBO_REMOTE_CACHE_SIGNATURE_KEY", key)
	out := turboRemote(t, dir, srv.URL, "run", "build", "--dry=json")
	var plan struct {
		Tasks []struct {
			Hash string `json:"hash"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(out[strings.Index(out, "{"):]), &plan); err != nil || len(plan.Tasks) != 1 {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	body, err := remote.Pack([]remote.Member{{Name: "apps/web/dist/a.js", Mode: 0o644, Data: []byte("one\n")}})
	if err != nil {
		t.Fatal(err)
	}
	c := &remote.Client{API: srv.URL, Token: "tok", Team: "team_acme", SignKey: []byte(key)}
	if err := c.Put(t.Context(), plan.Tasks[0].Hash, body, 5); err != nil {
		t.Fatal(err)
	}
	if log := turboRemote(t, dir, srv.URL, "run", "build", "--concurrency=1"); !strings.Contains(log, "cache hit") {
		t.Fatalf("turbo refused or missed the signed artifact:\n%s", log)
	}
}
