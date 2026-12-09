package jsonfile

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/port"
)

func futureFlagTargets(f *port.FutureFlags) map[string]*bool {
	return map[string]*bool{
		"globalConfiguration": &f.GlobalConfiguration, "affectedUsingTaskInputs": &f.AffectedUsingTaskInputs,
		"filterUsingTasks": &f.FilterUsingTasks, "watchUsingTaskInputs": &f.WatchUsingTaskInputs,
		"hashFilePermissions": &f.HashFilePermissions, "errorsOnlyShowHash": &f.ErrorsOnlyShowHash,
		"longerSignatureKey": &f.LongerSignatureKey, "githubActionsRemoteBaseRefFallback": &f.GithubActionsRemoteBaseRefFallback,
		"pruneIncludesGlobalFiles": &f.PruneIncludesGlobalFiles, "strictTaskEntrypointSelection": &f.StrictTaskEntrypointSelection,
		"experimentalObservability": &f.ExperimentalObservability,
	}
}

func futureFlagsOf(raw json.RawMessage) (port.FutureFlags, []string, error) {
	var f port.FutureFlags
	if raw == nil {
		return f, nil, nil
	}
	known := futureFlagTargets(&f)
	fields, _, err := object(raw, "futureFlags", nil, "")
	if err != nil {
		return f, nil, err
	}
	var unknown []string
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		into, ok := known[name]
		if !ok {
			unknown = append(unknown, name)
			continue
		}
		if err := decode(fields[name], into, "futureFlags "+name, "true or false"); err != nil {
			return f, nil, err
		}
	}
	if len(unknown) == 0 {
		return f, nil, nil
	}
	return f, []string{fmt.Sprintf("futureFlags %s are ignored: shinsoku does not know them", strings.Join(unknown, ", "))}, nil
}

var globalRenames = map[string]string{"inputs": "globalDependencies", "env": "globalEnv", "passThroughEnv": "globalPassThroughEnv"}

var globalSame = []string{"ui", "envMode", "cacheDir", "cacheMaxAge", "cacheMaxSize", "concurrency", "daemon", "noUpdateNotifier",
	"dangerouslyDisablePackageManagerCheck", "remoteCache", "experimentalObservability"}

func liftGlobal(top map[string]json.RawMessage, on bool) (map[string]json.RawMessage, []string, error) {
	if !on {
		if top["global"] != nil {
			return nil, nil, fmt.Errorf(`global needs futureFlags.globalConfiguration (fix: add "futureFlags": {"globalConfiguration": true}, or keep the keys at the root)`)
		}
		return top, nil, nil
	}
	moved := [][2]string{{"globalDependencies", "inputs"}, {"globalEnv", "env"}, {"env", "env"}, {"globalPassThroughEnv", "passThroughEnv"}}
	for _, k := range globalSame {
		moved = append(moved, [2]string{k, k})
	}
	for _, m := range moved {
		if top[m[0]] != nil {
			return nil, nil, fmt.Errorf("key %s is not read at the root with futureFlags.globalConfiguration (fix: move it to global.%s)", m[0], m[1])
		}
	}
	if top["global"] == nil {
		return top, nil, nil
	}
	fields, _, err := object(top["global"], "global", slices.Concat(slices.Collect(maps.Keys(globalRenames)), globalSame),
		"global takes inputs, env, passThroughEnv and "+strings.Join(globalSame, ", "))
	if err != nil {
		return nil, nil, err
	}
	out := maps.Clone(top)
	delete(out, "global")
	var inputs []string
	for key, raw := range fields {
		switch key {
		case "inputs":
			if err := decode(raw, &inputs, "global inputs", "a list of globs"); err != nil {
				return nil, nil, err
			}
			if inputs == nil {
				inputs = []string{}
			}
		default:
			name := key
			if to, ok := globalRenames[key]; ok {
				name = to
			}
			out[name] = raw
		}
	}
	return out, inputs, nil
}

var otelKeys = []string{"enabled", "protocol", "endpoint", "headers", "timeoutMs", "intervalMs", "resource", "metrics", "useRemoteCacheToken"}

var otelMetricKeys = []string{"runSummary", "taskDetails", "runAttributes", "taskAttributes"}

const otelFix = "otel takes enabled, protocol (grpc or http/protobuf), endpoint (https), headers, timeoutMs, intervalMs, resource, metrics and useRemoteCacheToken"

func observabilityOf(raw json.RawMessage, on bool) (*port.Otel, error) {
	if !on {
		return nil, fmt.Errorf(`experimentalObservability needs futureFlags.experimentalObservability (fix: add "futureFlags": {"experimentalObservability": true})`)
	}
	top, _, err := object(raw, "experimentalObservability", []string{"otel"}, "experimentalObservability takes otel")
	if err != nil {
		return nil, err
	}
	if top["otel"] == nil {
		return &port.Otel{}, nil
	}
	fields, _, err := object(top["otel"], "experimentalObservability otel", otelKeys, otelFix)
	if err != nil {
		return nil, err
	}
	o := &port.Otel{}
	where := "experimentalObservability otel "
	if err := decode(fields["enabled"], &o.Enabled, where+"enabled", "true or false"); err != nil {
		return nil, err
	}
	if err := decode(fields["useRemoteCacheToken"], &o.UseRemoteCacheToken, where+"useRemoteCacheToken", "true or false"); err != nil {
		return nil, err
	}
	if err := decode(fields["protocol"], &o.Protocol, where+"protocol", "grpc or http/protobuf"); err != nil {
		return nil, err
	}
	if err := decode(fields["endpoint"], &o.Endpoint, where+"endpoint", "an https URL"); err != nil {
		return nil, err
	}
	if o.Endpoint != "" {
		if u, err := url.Parse(o.Endpoint); err != nil || u.Scheme != "https" || u.Host == "" {
			return nil, fmt.Errorf("%sendpoint %q is not an https URL (fix: https://collector.example.com:4318)", where, o.Endpoint)
		}
	}
	for key, into := range map[string]*map[string]string{"headers": &o.Headers, "resource": &o.Resource} {
		if err := decode(fields[key], into, where+key, "an object of strings"); err != nil {
			return nil, err
		}
	}
	for key, into := range map[string]*time.Duration{"timeoutMs": &o.Timeout, "intervalMs": &o.Interval} {
		var ms int64
		if err := decode(fields[key], &ms, where+key, "a whole number of milliseconds"); err != nil {
			return nil, err
		}
		if ms < 0 {
			return nil, fmt.Errorf("%s%s is %d (fix: a whole number of milliseconds)", where, key, ms)
		}
		*into = time.Duration(ms) * time.Millisecond
	}
	if fields["metrics"] != nil {
		if err := otelMetrics(fields["metrics"], o); err != nil {
			return nil, err
		}
	}
	return o, nil
}

func otelMetrics(raw json.RawMessage, o *port.Otel) error {
	where := "experimentalObservability otel metrics"
	m, _, err := object(raw, where, otelMetricKeys, "metrics takes runSummary, taskDetails, runAttributes and taskAttributes")
	if err != nil {
		return err
	}
	if err := decode(m["runSummary"], &o.RunSummary, where+" runSummary", "true or false"); err != nil {
		return err
	}
	if err := decode(m["taskDetails"], &o.TaskDetails, where+" taskDetails", "true or false"); err != nil {
		return err
	}
	for key, flags := range map[string]map[string]*bool{
		"runAttributes":  {"id": &o.RunID, "scmRevision": &o.ScmRevision},
		"taskAttributes": {"id": &o.TaskID, "hashes": &o.TaskHashes},
	} {
		if m[key] == nil {
			continue
		}
		attrs, _, err := object(m[key], where+" "+key, slices.Collect(maps.Keys(flags)), key+" takes "+strings.Join(slices.Sorted(maps.Keys(flags)), " and "))
		if err != nil {
			return err
		}
		for name, into := range flags {
			if err := decode(attrs[name], into, where+" "+key+" "+name, "true or false"); err != nil {
				return err
			}
		}
	}
	return nil
}

func futureDoc(f port.FutureFlags) ordered {
	var doc ordered
	for _, flag := range []struct {
		key string
		on  bool
	}{
		{"globalConfiguration", f.GlobalConfiguration}, {"affectedUsingTaskInputs", f.AffectedUsingTaskInputs},
		{"filterUsingTasks", f.FilterUsingTasks}, {"watchUsingTaskInputs", f.WatchUsingTaskInputs},
		{"hashFilePermissions", f.HashFilePermissions}, {"errorsOnlyShowHash", f.ErrorsOnlyShowHash},
		{"longerSignatureKey", f.LongerSignatureKey}, {"githubActionsRemoteBaseRefFallback", f.GithubActionsRemoteBaseRefFallback},
		{"pruneIncludesGlobalFiles", f.PruneIncludesGlobalFiles}, {"strictTaskEntrypointSelection", f.StrictTaskEntrypointSelection},
		{"experimentalObservability", f.ExperimentalObservability},
	} {
		if flag.on {
			doc = append(doc, pair{flag.key, true})
		}
	}
	return doc
}

func otelDoc(o port.Otel) ordered {
	otel := ordered{}
	if o.Enabled != nil {
		otel = append(otel, pair{"enabled", *o.Enabled})
	}
	for _, f := range [][2]string{{"protocol", o.Protocol}, {"endpoint", o.Endpoint}} {
		if f[1] != "" {
			otel = append(otel, pair{f[0], f[1]})
		}
	}
	if o.Headers != nil {
		otel = append(otel, pair{"headers", o.Headers})
	}
	for _, f := range []struct {
		key string
		d   time.Duration
	}{{"timeoutMs", o.Timeout}, {"intervalMs", o.Interval}} {
		if f.d > 0 {
			otel = append(otel, pair{f.key, f.d.Milliseconds()})
		}
	}
	if o.Resource != nil {
		otel = append(otel, pair{"resource", o.Resource})
	}
	var metrics ordered
	for _, f := range []struct {
		key string
		on  *bool
	}{{"runSummary", o.RunSummary}, {"taskDetails", o.TaskDetails}} {
		if f.on != nil {
			metrics = append(metrics, pair{f.key, *f.on})
		}
	}
	for _, group := range []struct {
		key   string
		attrs ordered
	}{
		{"runAttributes", ordered{{"id", o.RunID}, {"scmRevision", o.ScmRevision}}},
		{"taskAttributes", ordered{{"id", o.TaskID}, {"hashes", o.TaskHashes}}},
	} {
		var on ordered
		for _, a := range group.attrs {
			if a.val == true {
				on = append(on, a)
			}
		}
		if len(on) > 0 {
			metrics = append(metrics, pair{group.key, on})
		}
	}
	if len(metrics) > 0 {
		otel = append(otel, pair{"metrics", metrics})
	}
	if o.UseRemoteCacheToken {
		otel = append(otel, pair{"useRemoteCacheToken", true})
	}
	return ordered{{"otel", otel}}
}

func globalDoc(doc ordered, inputs []string) (ordered, error) {
	var root, global ordered
	if inputs != nil {
		global = append(global, pair{"inputs", inputs})
	}
	for _, p := range doc {
		switch {
		case p.key == "globalDependencies":
			return nil, fmt.Errorf("globalDependencies has no place with futureFlags.globalConfiguration (fix: give the globs as global inputs): %w", port.ErrInvalid)
		case slices.Contains(globalSame, p.key):
			global = append(global, p)
		default:
			root = append(root, p)
		}
	}
	if len(global) > 0 {
		root = append(root, pair{"global", global})
	}
	return root, nil
}
