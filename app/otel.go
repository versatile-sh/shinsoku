package app

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/otlp"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
	"github.com/versatile-sh/shinsoku/version"
)

const (
	otelGRPC     = "grpc"
	otelHTTP     = "http/protobuf"
	otelEnvStart = "TURBO_EXPERIMENTAL_OTEL_"
	otelFlag     = "experimental-otel-"
)

var otelSettings = []struct{ env, flag string }{
	{"ENABLED", "enabled"}, {"PROTOCOL", "protocol"}, {"ENDPOINT", "endpoint"}, {"HEADERS", "header"},
	{"TIMEOUT_MS", "timeout-ms"}, {"INTERVAL_MS", "interval-ms"}, {"RESOURCE", "resource"},
	{"METRICS_RUN_SUMMARY", "metrics-run-summary"}, {"METRICS_TASK_DETAILS", "metrics-task-details"},
	{"METRICS_RUN_ATTRIBUTES_ID", ""}, {"METRICS_RUN_ATTRIBUTES_SCM_REVISION", ""},
	{"METRICS_TASK_ATTRIBUTES_ID", ""}, {"METRICS_TASK_ATTRIBUTES_HASHES", ""},
	{"USE_REMOTE_CACHE_TOKEN", "use-remote-cache-token"},
}

type otelValue struct {
	into   *map[string]string
	name   string
	isBool bool
	list   bool
}

func (v otelValue) String() string { return "" }

func (v otelValue) Set(s string) error {
	if *v.into == nil {
		*v.into = map[string]string{}
	}
	if prev := (*v.into)[v.name]; v.list && prev != "" {
		s = prev + "," + s
	}
	(*v.into)[v.name] = s
	return nil
}

func (v otelValue) IsBoolFlag() bool { return v.isBool }

func otelFlags(fs *flag.FlagSet, into *map[string]string) {
	for _, s := range otelSettings {
		if s.flag == "" {
			continue
		}
		isBool := s.flag == "enabled" || strings.HasPrefix(s.flag, "metrics-") || s.flag == "use-remote-cache-token"
		fs.Var(otelValue{into: into, name: s.env, isBool: isBool, list: s.flag == "header" || s.flag == "resource"}, otelFlag+s.flag, "")
	}
}

func resolveOtel(cfg *port.Otel, flags map[string]string, lookup lookupFunc) (port.Otel, error) {
	o := port.Otel{}
	if cfg != nil {
		o = *cfg
	}
	for _, s := range otelSettings {
		raw, ok := flags[s.env]
		where := "--" + otelFlag + s.flag
		if !ok {
			if raw, ok = lookup(otelEnvStart + s.env); !ok || raw == "" {
				continue
			}
			where = otelEnvStart + s.env
		}
		if err := setOtel(&o, s.env, raw, where); err != nil {
			return port.Otel{}, err
		}
	}
	return o, nil
}

func setOtel(o *port.Otel, key, raw, where string) error {
	flag := func(into *bool) error {
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return badUsage(fmt.Sprintf("%s=%s: give true or false", where, raw))
		}
		*into = b
		return nil
	}
	ptr := func(into **bool) error {
		var b bool
		err := flag(&b)
		*into = &b
		return err
	}
	ms := func(into *time.Duration) error {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			return badUsage(fmt.Sprintf("%s=%s: give a whole number of milliseconds", where, raw))
		}
		*into = time.Duration(n) * time.Millisecond
		return nil
	}
	pairs := func(into *map[string]string) error {
		m, err := otelPairs(raw)
		if err != nil {
			return badUsage(fmt.Sprintf("%s: %v (fix: key=value pairs separated by commas)", where, err))
		}
		*into = m
		return nil
	}
	switch key {
	case "ENABLED":
		return ptr(&o.Enabled)
	case "PROTOCOL":
		o.Protocol = raw
	case "ENDPOINT":
		o.Endpoint = raw
	case "HEADERS":
		return pairs(&o.Headers)
	case "RESOURCE":
		return pairs(&o.Resource)
	case "TIMEOUT_MS":
		return ms(&o.Timeout)
	case "INTERVAL_MS":
		return ms(&o.Interval)
	case "METRICS_RUN_SUMMARY":
		return ptr(&o.RunSummary)
	case "METRICS_TASK_DETAILS":
		return ptr(&o.TaskDetails)
	case "METRICS_RUN_ATTRIBUTES_ID":
		return flag(&o.RunID)
	case "METRICS_RUN_ATTRIBUTES_SCM_REVISION":
		return flag(&o.ScmRevision)
	case "METRICS_TASK_ATTRIBUTES_ID":
		return flag(&o.TaskID)
	case "METRICS_TASK_ATTRIBUTES_HASHES":
		return flag(&o.TaskHashes)
	case "USE_REMOTE_CACHE_TOKEN":
		return flag(&o.UseRemoteCacheToken)
	}
	return nil
}

func otelPairs(raw string) (map[string]string, error) {
	out := map[string]string{}
	for part := range strings.SplitSeq(raw, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if k = strings.TrimSpace(k); !ok || k == "" {
			return nil, fmt.Errorf("an entry has no key=value form")
		}
		out[k] = strings.TrimSpace(v)
	}
	return out, nil
}

type otelOffError struct{ why string }

func (o otelOffError) Error() string { return cmp.Or(o.why, "OpenTelemetry export is off") }

type otelExport struct {
	cfg    port.Otel
	target string
	token  string
	client *http.Client
}

func newOtelExport(o port.Otel, token string, client *http.Client) (*otelExport, error) {
	if o.Enabled != nil && !*o.Enabled || o.Enabled == nil && o.Endpoint == "" {
		return nil, otelOffError{}
	}
	if o.Endpoint == "" {
		return nil, badUsage("OpenTelemetry export is enabled with no endpoint (fix: set experimentalObservability.otel.endpoint or TURBO_EXPERIMENTAL_OTEL_ENDPOINT)")
	}
	switch o.Protocol {
	case "", otelGRPC:
		return nil, otelOffError{why: "OpenTelemetry protocol grpc is not supported by shinsoku, so nothing is exported (fix: protocol http/protobuf, and the collector's OTLP/HTTP port, usually 4318)"}
	case otelHTTP:
	default:
		return nil, otelOffError{why: fmt.Sprintf("OpenTelemetry protocol %q is unknown, so nothing is exported (fix: http/protobuf)", o.Protocol)}
	}
	target, err := otlp.MetricsURL(o.Endpoint)
	if err != nil {
		return nil, badUsage(err.Error() + " (fix: https://collector.example.com:4318)")
	}
	if o.Timeout == 0 {
		o.Timeout = 10 * time.Second
	}
	if !o.UseRemoteCacheToken {
		token = ""
	}
	sent := &http.Client{Timeout: o.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if client != nil {
		sent.Transport, sent.Jar = client.Transport, client.Jar
	}
	return &otelExport{cfg: o, target: target, token: token, client: sent}, nil
}

func (x *otelExport) send(ctx context.Context, r schema.Report, exitCode int, stderr io.Writer) {
	headers := map[string]string{}
	for k, v := range x.cfg.Headers {
		headers[k] = v
	}
	if x.token != "" {
		headers["Authorization"] = "Bearer " + x.token
	}
	body := otlp.Encode(otelBatch(x.cfg, r, exitCode))
	if err := otlp.Post(context.WithoutCancel(ctx), x.client, x.target, headers, body, x.cfg.Timeout); err != nil {
		fmt.Fprintf(stderr, "shinsoku: OpenTelemetry export to %s failed: %v\n", x.target, err)
	}
}

func otelBatch(o port.Otel, r schema.Report, exitCode int) otlp.Batch {
	resource := []otlp.Attr{{Key: "service.name", Value: cmp.Or(o.Resource["service.name"], "turborepo")}}
	for _, k := range slices.Sorted(maps.Keys(o.Resource)) {
		if k != "service.name" {
			resource = append(resource, otlp.Attr{Key: k, Value: o.Resource[k]})
		}
	}
	run := []otlp.Attr{{Key: "turbo.run.exit_code", Value: int64(exitCode)}, {Key: "turbo.version", Value: version.Number}}
	if o.RunID {
		run = append(run, otlp.Attr{Key: "turbo.run.id", Value: r.Start.UTC().Format(time.RFC3339Nano)})
	}
	if o.ScmRevision && r.Git != nil && r.Git.Head != "" {
		run = append(run, otlp.Attr{Key: "turbo.scm.revision", Value: r.Git.Head})
	}
	b := otlp.Batch{Resource: resource, Scope: "turborepo", ScopeVersion: version.Number, Start: r.Start, End: r.Start.Add(time.Duration(r.WallMS) * time.Millisecond)}
	if o.RunSummary == nil || *o.RunSummary {
		attempted, failed, cached := 0, 0, 0
		for _, s := range r.Steps {
			switch s.Status {
			case schema.StatusSkipped, schema.StatusUnaffected:
				continue
			case schema.StatusFailed, schema.StatusTimedOut:
				failed++
			case schema.StatusCached:
				cached++
			}
			attempted++
		}
		b.Metrics = append(b.Metrics,
			otlp.Metric{Name: "turbo.run.duration_ms", Description: "Turborepo run duration in milliseconds", Unit: "ms", Kind: otlp.Histogram, Points: []otlp.Point{{Attrs: run, Value: float64(r.WallMS)}}},
			otlp.Metric{Name: "turbo.run.tasks.attempted", Description: "Tasks attempted in the run", Kind: otlp.Sum, Points: []otlp.Point{{Attrs: run, Value: float64(attempted)}}},
			otlp.Metric{Name: "turbo.run.tasks.failed", Description: "Tasks that failed in the run", Kind: otlp.Sum, Points: []otlp.Point{{Attrs: run, Value: float64(failed)}}},
			otlp.Metric{Name: "turbo.run.tasks.cached", Description: "Tasks served from the cache in the run", Kind: otlp.Sum, Points: []otlp.Point{{Attrs: run, Value: float64(cached)}}},
		)
	}
	if o.TaskDetails != nil && *o.TaskDetails {
		b.Metrics = append(b.Metrics, otelTasks(o, r, run)...)
	}
	return b
}

func otelTasks(o port.Otel, r schema.Report, run []otlp.Attr) []otlp.Metric {
	duration := otlp.Metric{Name: "turbo.task.duration_ms", Description: "Task duration in milliseconds", Unit: "ms", Kind: otlp.Histogram}
	events := otlp.Metric{Name: "turbo.task.cache.events", Description: "Cache hits and misses of tasks", Kind: otlp.Sum}
	for _, s := range r.Steps {
		if s.Status == schema.StatusSkipped || s.Status == schema.StatusUnaffected {
			continue
		}
		name, pkg := s.ID, ""
		if p, t, ok := strings.Cut(s.ID, "#"); ok {
			pkg, name = p, t
		}
		attrs := append(append([]otlp.Attr(nil), run...),
			otlp.Attr{Key: "turbo.task.name", Value: name}, otlp.Attr{Key: "turbo.task.package", Value: pkg},
			otlp.Attr{Key: "turbo.task.exit_code", Value: int64(s.ExitCode)})
		if o.TaskID {
			attrs = append(attrs, otlp.Attr{Key: "turbo.task.id", Value: s.ID})
		}
		if o.TaskHashes && s.Cache != nil && s.Cache.Key != "" {
			attrs = append(attrs, otlp.Attr{Key: "turbo.task.hash", Value: s.Cache.Key})
		}
		duration.Points = append(duration.Points, otlp.Point{Attrs: attrs, Value: float64(s.WallMS)})
		status, source := "miss", ""
		if s.Status == schema.StatusCached {
			status, source = "hit", "local"
			if s.Cache != nil && s.Cache.From != "" {
				source = s.Cache.From
			}
		}
		cacheAttrs := append(append([]otlp.Attr(nil), attrs...), otlp.Attr{Key: "turbo.task.cache_status", Value: status})
		if source != "" {
			cacheAttrs = append(cacheAttrs, otlp.Attr{Key: "turbo.task.cache_source", Value: source})
		}
		events.Points = append(events.Points, otlp.Point{Attrs: cacheAttrs, Value: 1})
	}
	return []otlp.Metric{duration, events}
}
