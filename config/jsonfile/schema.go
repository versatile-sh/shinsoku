package jsonfile

import (
	"maps"
	"slices"

	"github.com/versatile-sh/shinsoku/config/schemadoc"
	"github.com/versatile-sh/shinsoku/port"
)

type defs = map[string]schemadoc.Schema

// Schema is the JSON Schema of shinsoku.json, built from the key lists the loader checks so that both accept the same keys.
func Schema() []byte {
	return schemadoc.Marshal(schemadoc.Document("shinsoku.json", rootSchema()))
}

func rootSchema() schemadoc.Schema {
	return schemadoc.Object("shinsoku.json: one gate named check, shaped like turbo.json, whose tasks are its steps.", pick(slices.Concat(topKeys, ignoredTop()), topDefs()), "tasks")
}

func pick(keys []string, from defs) defs {
	out := defs{}
	for _, k := range keys {
		d, ok := from[k]
		if !ok {
			panic("jsonfile schema: no definition for " + k)
		}
		out[k] = d
	}
	for k := range from {
		if !slices.Contains(keys, k) {
			panic("jsonfile schema: " + k + " is defined but the loader does not accept it")
		}
	}
	return out
}

func envSchema(desc string) schemadoc.Schema {
	return schemadoc.Either(desc, schemadoc.Strings("Names of variables that reach the cache key and the task, for example NODE_ENV, NEXT_PUBLIC_* or !SECRET."), schemadoc.Dict("Variables set to a value for every task.", schemadoc.Schema{"type": "string"}))
}

func topDefs() defs {
	d := defs{
		"$schema":                   schemadoc.Str("Address of this schema, for editors; the loader does not read its value."),
		"tasks":                     schemadoc.Dict("The tasks, by name. A task is a step of the check.", taskSchema()),
		"globalDependencies":        schemadoc.Strings("Globs of files that reach every task's cache key and every --affected selection."),
		"globalEnv":                 envSchema("Variables every task gets; names, or names with values. The same as env."),
		"env":                       envSchema("Variables every task gets; names, or names with values. The same as globalEnv."),
		"globalPassThroughEnv":      schemadoc.Strings("Names of variables every task gets that do not reach the cache key."),
		"envMode":                   schemadoc.Enum("strict (the default) gives a task only the base environment and what it declares; loose gives it every variable.", "loose", "strict"),
		"concurrency":               schemadoc.Either("Tasks running at once: a whole number or a percentage of the CPUs such as 50%.", schemadoc.Int("", 1), schemadoc.Schema{"type": "string"}),
		"cache":                     cacheSchema(),
		"cacheDir":                  schemadoc.Str("Keep cache entries in this folder, relative to the project, instead of the user cache folder. Needs cache."),
		"cacheMaxAge":               schemadoc.Str("Entries older than this are evicted, for example 7d. Needs cache."),
		"cacheMaxSize":              schemadoc.Str("The cache is trimmed to this size, for example 2gb. Needs cache."),
		"tools":                     schemadoc.Strings("Commands whose output is part of every key, for example go version."),
		"ui":                        schemadoc.Enum("What a run shows: stream prints start and end lines, tui is an interactive view.", "stream", "tui"),
		"boundaries":                boundariesSchema(),
		"remoteCache":               remoteCacheSchema(),
		"futureFlags":               futureFlagsSchema(),
		"global":                    globalSchema(),
		"experimentalObservability": schemadoc.Object("Export run metrics over OTLP; needs futureFlags.experimentalObservability.", defs{"otel": otelSchema()}),
		"agentGuidance":             schemadoc.Bool("true makes run keep shinsoku's own block of AGENTS.md."),
	}
	for _, r := range ignoredTopTable {
		d[r.key] = schemadoc.Schema{"deprecated": true, "description": "Accepted and ignored: " + r.why + "."}
	}
	return d
}

func cacheSchema() schemadoc.Schema {
	return schemadoc.Object("Turns the result cache on; leave it out to run without a cache.", defs{
		"agreements": schemadoc.Int("Matching runs a task must show before its cached result is served instead of running it. At least 1.", 1),
		"store":      schemadoc.Str("The cache store to use; leave it out for the local one."),
		"ignore-env": schemadoc.Strings("Names of inherited variables that never reach a cache key."),
	}, "agreements")
}

func remoteCacheSchema() schemadoc.Schema {
	return schemadoc.Object("The remote cache, in Turborepo's shape.", pick(remoteCacheKeys, defs{
		"enabled":       schemadoc.Bool("false turns the remote cache off."),
		"signature":     schemadoc.Bool("Sign uploads and require a valid signature on downloads."),
		"preflight":     schemadoc.Bool("Send an OPTIONS request before each remote request."),
		"timeout":       schemadoc.Int("Bound of every remote request, in whole seconds; 0 is the default.", 0),
		"uploadTimeout": schemadoc.Int("Bound of an upload, in whole seconds; 0 is the default.", 0),
		"apiUrl":        schemadoc.Str("The remote cache API, an http or https URL."),
		"loginUrl":      schemadoc.Str("Ignored: shinsoku login reads a token and opens no login page."),
		"teamId":        schemadoc.Str("The team id, starting team_."),
		"teamSlug":      schemadoc.Str("The team slug."),
	}))
}

func futureFlagsSchema() schemadoc.Schema {
	flags := defs{}
	for name := range futureFlagTargets(&port.FutureFlags{}) {
		flags[name] = schemadoc.Bool("Turns on the Turborepo future flag " + name + ".")
	}
	return schemadoc.Open("Turborepo future flags; a flag shinsoku does not know prints one notice.", flags)
}

func globalSchema() schemadoc.Schema {
	keys := slices.Concat(slices.Sorted(maps.Keys(globalRenames)), globalSame)
	all := defs{}
	for _, k := range keys {
		all[k] = schemadoc.Any("The root key " + k + ", moved under global by futureFlags.globalConfiguration.")
	}
	return schemadoc.Object("The root keys, moved here when futureFlags.globalConfiguration is on.", all)
}

func otelSchema() schemadoc.Schema {
	return schemadoc.Object("The OTLP export of a run.", pick(otelKeys, defs{
		"enabled":             schemadoc.Bool("Export the run's metrics when it ends."),
		"protocol":            schemadoc.Str("The OTLP protocol: http/protobuf; grpc exports nothing and prints the fix."),
		"endpoint":            schemadoc.Str("The collector, an https URL."),
		"headers":             schemadoc.Dict("Headers sent with the export, never printed.", schemadoc.Schema{"type": "string"}),
		"timeoutMs":           schemadoc.Int("Bound of the export in milliseconds.", 0),
		"intervalMs":          schemadoc.Int("Export interval in milliseconds, kept for parity: a run exports once.", 0),
		"resource":            schemadoc.Dict("Resource attributes of the export.", schemadoc.Schema{"type": "string"}),
		"metrics":             metricsSchema(),
		"useRemoteCacheToken": schemadoc.Bool("Send the remote cache token as the Bearer authorization of the export."),
	}))
}

func metricsSchema() schemadoc.Schema {
	return schemadoc.Object("Which metrics to send.", pick(otelMetricKeys, defs{
		"runSummary":     schemadoc.Bool("Send the run metrics; default true."),
		"taskDetails":    schemadoc.Bool("Send the per-task metrics; default false."),
		"runAttributes":  schemadoc.Object("Attributes of the run metrics.", defs{"id": schemadoc.Bool("Add the run id."), "scmRevision": schemadoc.Bool("Add the commit.")}),
		"taskAttributes": schemadoc.Object("Attributes of the task metrics.", defs{"id": schemadoc.Bool("Add the task id."), "hashes": schemadoc.Bool("Add the task's cache key.")}),
	}))
}

func permissionsSchema(desc string) schemadoc.Schema {
	return schemadoc.Object(desc, defs{
		"allow": schemadoc.Strings("Tags or package names allowed; an empty list allows nothing."),
		"deny":  schemadoc.Strings("Tags or package names denied."),
	})
}

func boundariesSchema() schemadoc.Schema {
	rules := schemadoc.Object("The rules of one tag.", defs{
		"dependencies": permissionsSchema("What a package with this tag may depend on."),
		"dependents":   permissionsSchema("What may depend on a package with this tag."),
	})
	return schemadoc.Object("Rules for shinsoku boundaries, in Turborepo's shape.", defs{
		"tags":                 schemadoc.Dict("Rules by tag.", rules),
		"implicitDependencies": schemadoc.Strings("Packages any package may import without declaring them."),
		"dependencies":         permissionsSchema("Rules for every package's dependencies."),
		"dependents":           permissionsSchema("Rules for every package's dependents."),
	})
}

func taskSchema() schemadoc.Schema {
	return schemadoc.Object("One task: a step of the check.", pick(slices.Concat(taskKeys, ignoredTask()), defs{
		"command":        schemadoc.Either("A command, or a list of commands run in order through sh -c. A task without one runs the package.json script of its name.", schemadoc.Schema{"type": "string"}, schemadoc.Strings("")),
		"dependsOn":      schemadoc.Strings("Tasks that must pass first: a name, ^name for the same task of the packages this one depends on, or package#name."),
		"inputs":         schemadoc.List("Globs of the files the task reads, and objects that defer the choice to when the task starts.", inputSchema()),
		"outputs":        schemadoc.Strings("Globs of the files the task writes, restored on a cache hit; an empty list says it writes none."),
		"cache":          schemadoc.Bool("false means this task is never cached."),
		"outputLogs":     schemadoc.Enum("What the task shows: full, hash-only, new-only, errors-only or none; the --output-logs flag wins.", "full", "hash-only", "new-only", "errors-only", "none"),
		"env":            envSchema("Variables the task gets; names, or names with values."),
		"passThroughEnv": schemadoc.Strings("Names of variables the task gets that do not reach its cache key."),
		"dir":            schemadoc.Str("The directory the task runs in, relative to the project root."),
		"locks":          schemadoc.Strings("Named resources: two tasks that share a lock never run together."),
		"isolate":        schemadoc.Enum("worktree runs the task in a fresh detached git worktree of HEAD.", "worktree"),
		"timeout":        schemadoc.Str("How long the task may run before its process group is killed, for example 90s or 30m."),
		"go":             goSchema(),
		"persistent":     schemadoc.Bool("The task never ends, such as a dev server."),
		"interactive":    schemadoc.Bool("The task reads the terminal."),
		"interruptible":  schemadoc.Bool("A persistent task that a change may restart."),
		"with":           schemadoc.Strings("Persistent tasks started together with this one."),
		"tags":           schemadoc.Strings("Labels the task answers to in --filter tag:<label>."),
		"description":    schemadoc.Str("What the task is for, shown by ls and query."),
	}))
}

func inputSchema() schemadoc.Schema {
	return schemadoc.Either("A glob, or an object that picks the files when the task starts.", schemadoc.Schema{"type": "string"}, schemadoc.Object("Files chosen when the task starts.", defs{
		"mode":  schemadoc.Enum("jit hashes the globs when the task starts; dependencyOutputs hashes the outputs of the tasks it depends on.", "jit", "dependencyOutputs"),
		"globs": schemadoc.Strings("The globs to hash."),
		"from":  schemadoc.Strings("With dependencyOutputs: the dependsOn entries to read; leave it out for all of them."),
	}, "mode", "globs"))
}

func goSchema() schemadoc.Schema {
	return schemadoc.Object("Marks the task as a Go task: its cache key follows the Go packages it covers.", defs{
		"packages": schemadoc.Strings("go list patterns the task covers; empty means ./..."),
		"flags":    schemadoc.Str("One string of build flags passed to go list, for example -tags or -mod."),
	})
}
