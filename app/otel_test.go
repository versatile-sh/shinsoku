package app_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

type collector struct {
	mu     sync.Mutex
	status int
	paths  []string
	heads  []http.Header
	bodies [][]byte
}

func (c *collector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	c.mu.Lock()
	c.paths, c.heads, c.bodies = append(c.paths, r.URL.Path), append(c.heads, r.Header.Clone()), append(c.bodies, body)
	status := c.status
	c.mu.Unlock()
	if status != 0 {
		w.WriteHeader(status)
	}
}

func otelEnv(t *testing.T, c *collector, otel string) (app.Env, string) {
	t.Helper()
	srv := httptest.NewTLSServer(c)
	t.Cleanup(srv.Close)
	file := `{"futureFlags":{"experimentalObservability":true},"experimentalObservability":{"otel":` + strings.ReplaceAll(otel, "URL", srv.URL) + `},"tasks":{"hello":{"command":"echo hi"}}}`
	env := flagsEnv(t, map[string]string{"shinsoku.json": file})
	env.Registry.HTTP = srv.Client()
	return env, srv.URL
}

func TestOtelExportsTheRunMetricsOverHTTPProtobuf(t *testing.T) {
	c := &collector{}
	env, _ := otelEnv(t, c, `{"protocol":"http/protobuf","endpoint":"URL","headers":{"x-key":"s3cret"},"metrics":{"taskDetails":true,"taskAttributes":{"id":true}}}`)
	if r := cli(t, env, "run", "--no-cache"); r.code != app.ExitOK {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if len(c.bodies) != 1 || c.paths[0] != "/v1/metrics" {
		t.Fatalf("%d exports to %v", len(c.bodies), c.paths)
	}
	if h := c.heads[0]; h.Get("Content-Type") != "application/x-protobuf" || h.Get("X-Key") != "s3cret" || h.Get("Authorization") != "" {
		t.Fatalf("headers %v", h)
	}
	for _, want := range []string{"turbo.run.duration_ms", "turbo.run.tasks.attempted", "turbo.run.tasks.failed", "turbo.run.tasks.cached", "turbo.run.exit_code", "turbo.task.duration_ms", "turbo.task.cache.events", "turbo.task.id", "hello", "echo hi"} {
		if !bytes.Contains(c.bodies[0], []byte(want)) {
			t.Errorf("the export lacks %q", want)
		}
	}
}

func TestOtelSettingsComeFromVariablesAndFlagsTooAndTheFlagWins(t *testing.T) {
	c := &collector{}
	env, url := otelEnv(t, c, `{"enabled":false}`)
	env.Environ = append(env.Environ, "TURBO_EXPERIMENTAL_OTEL_ENDPOINT="+url+"/custom", "TURBO_EXPERIMENTAL_OTEL_PROTOCOL=http/protobuf", "TURBO_EXPERIMENTAL_OTEL_ENABLED=false")
	if r := cli(t, env, "run", "--no-cache"); r.code != app.ExitOK || len(c.bodies) != 0 {
		t.Fatalf("disabled: exit %d, %d exports\n%s", r.code, len(c.bodies), r.stderr)
	}
	r := cli(t, env, "run", "--no-cache", "--experimental-otel-enabled", "--experimental-otel-header=a=1", "--experimental-otel-header", "b=2", "--experimental-otel-metrics-run-summary=false", "--experimental-otel-metrics-task-details")
	if r.code != app.ExitOK || len(c.bodies) != 1 || c.paths[0] != "/custom" {
		t.Fatalf("exit %d, exports to %v\n%s", r.code, c.paths, r.stderr)
	}
	if h := c.heads[0]; h.Get("A") != "1" || h.Get("B") != "2" {
		t.Fatalf("headers %v", h)
	}
	if bytes.Contains(c.bodies[0], []byte("turbo.run.duration_ms")) || !bytes.Contains(c.bodies[0], []byte("turbo.task.duration_ms")) {
		t.Fatalf("metrics did not follow the flags")
	}
}

func TestOtelFailureIsPrintedWithoutHeadersAndNeverFailsTheRun(t *testing.T) {
	c := &collector{status: http.StatusUnauthorized}
	env, _ := otelEnv(t, c, `{"protocol":"http/protobuf","endpoint":"URL","headers":{"x-key":"s3cret"}}`)
	r := cli(t, env, "run", "--no-cache")
	if r.code != app.ExitOK || !strings.Contains(r.stderr, "OpenTelemetry export to") || !strings.Contains(r.stderr, "401") {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if strings.Contains(r.stdout+r.stderr, "s3cret") {
		t.Fatal("a header value was printed")
	}
}

func TestOtelRefusesWhatItCannotSendWithTheFix(t *testing.T) {
	for otel, want := range map[string]string{
		`{"endpoint":"URL"}`:                                      "grpc is not supported",
		`{"protocol":"grpc","endpoint":"URL"}`:                    "http/protobuf",
		`{"enabled":true,"protocol":"http/protobuf"}`:             "no endpoint",
		`{"protocol":"http/protobuf","endpoint":"http://x.test"}`: "not an https URL",
	} {
		env, _ := otelEnv(t, &collector{}, otel)
		if r := cli(t, env, "run", "--no-cache"); r.code != app.ExitUsage || !strings.Contains(r.stderr, want) {
			t.Errorf("%s: exit %d\n%s", otel, r.code, r.stderr)
		}
	}
	env, _ := otelEnv(t, &collector{}, `{"protocol":"http/protobuf","endpoint":"URL"}`)
	env.Environ = append(env.Environ, "TURBO_EXPERIMENTAL_OTEL_TIMEOUT_MS=soon")
	if r := cli(t, env, "run", "--no-cache"); r.code != app.ExitUsage || !strings.Contains(r.stderr, "TURBO_EXPERIMENTAL_OTEL_TIMEOUT_MS=soon") {
		t.Errorf("bad variable: exit %d\n%s", r.code, r.stderr)
	}
}
