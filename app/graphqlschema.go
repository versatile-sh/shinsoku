package app

import (
	"fmt"
	"strings"
)

type gqlArgDef struct{ name, typ string }

type gqlFieldDef struct {
	name string
	typ  string
	args []gqlArgDef
}

type gqlTypeDef struct {
	name   string
	fields []gqlFieldDef
	union  []string
}

const (
	gqlString      = "String"
	gqlStringReq   = "String!"
	gqlStrings     = "[String!]"
	gqlStringsReq  = "[String!]!"
	gqlIntReq      = "Int!"
	gqlBoolReq     = "Boolean!"
	gqlTypeQuery   = "Query"
	gqlTypePackage = "Package"
	gqlTypeTask    = "Task"
	gqlTypePkgs    = "PackageArray"
	gqlTypeTasks   = "TaskArray"
	gqlTypeEnv     = "Environment"
	gqlTypeReason  = "PackageChangeReason"
	gqlFileChanged = "FileChanged"
	gqlGlobalDeps  = "GlobalDepsChanged"
	gqlLockfile    = "LockfileChanged"
	gqlDependency  = "DependencyChanged"
	gqlScmError    = "ScmError"
)

var gqlRefs = []gqlArgDef{{"base", gqlString}, {"head", gqlString}}

var gqlSchema = []gqlTypeDef{
	{name: gqlTypeQuery, fields: []gqlFieldDef{
		{name: "packages", typ: gqlTypePkgs + "!"},
		{name: "package", typ: gqlTypePackage, args: []gqlArgDef{{"name", gqlStringReq}}},
		{name: "affectedPackages", typ: gqlTypePkgs + "!", args: gqlRefs},
		{name: "affectedTasks", typ: gqlTypeTasks + "!", args: append(append([]gqlArgDef{}, gqlRefs...), gqlArgDef{"tasks", gqlStrings})},
		{name: "globalEnvironment", typ: gqlTypeEnv + "!"},
	}},
	{name: gqlTypePkgs, fields: []gqlFieldDef{
		{name: "items", typ: "[" + gqlTypePackage + "!]!"},
		{name: "length", typ: gqlIntReq},
		{name: "count", typ: gqlIntReq},
	}},
	{name: gqlTypeTasks, fields: []gqlFieldDef{
		{name: "items", typ: "[" + gqlTypeTask + "!]!"},
		{name: "length", typ: gqlIntReq},
		{name: "count", typ: gqlIntReq},
		{name: "withDependencies", typ: gqlTypeTasks + "!"},
	}},
	{name: gqlTypePackage, fields: []gqlFieldDef{
		{name: "name", typ: gqlStringReq},
		{name: "path", typ: gqlStringReq},
		{name: "tasks", typ: gqlTypeTasks + "!"},
		{name: "directDependencies", typ: gqlTypePkgs + "!"},
		{name: "allDependencies", typ: gqlTypePkgs + "!"},
		{name: "directDependents", typ: gqlTypePkgs + "!"},
		{name: "allDependents", typ: gqlTypePkgs + "!"},
		{name: "reason", typ: gqlTypeReason},
	}},
	{name: gqlTypeTask, fields: []gqlFieldDef{
		{name: "name", typ: gqlStringReq},
		{name: "fullName", typ: gqlStringReq},
		{name: "package", typ: gqlTypePackage},
		{name: "script", typ: gqlString},
		{name: "command", typ: gqlString},
		{name: "directDependencies", typ: gqlTypeTasks + "!"},
		{name: "allDependencies", typ: gqlTypeTasks + "!"},
		{name: "withDependencies", typ: gqlTypeTasks + "!"},
		{name: "environment", typ: gqlTypeEnv + "!"},
		{name: "tags", typ: gqlStringsReq},
		{name: "inputs", typ: gqlStringsReq},
		{name: "outputs", typ: gqlStringsReq},
		{name: "cache", typ: gqlBoolReq},
		{name: "persistent", typ: gqlBoolReq},
		{name: "reason", typ: gqlTypeReason},
	}},
	{name: gqlTypeEnv, fields: []gqlFieldDef{
		{name: "env", typ: gqlStringsReq},
		{name: "passThroughEnv", typ: gqlStringsReq},
	}},
	{name: gqlTypeReason, union: []string{gqlFileChanged, gqlGlobalDeps, gqlLockfile, gqlDependency, gqlScmError}},
	{name: gqlFileChanged, fields: []gqlFieldDef{{name: "filePath", typ: gqlStringReq}}},
	{name: gqlGlobalDeps, fields: []gqlFieldDef{{name: "filePath", typ: gqlStringReq}}},
	{name: gqlLockfile, fields: []gqlFieldDef{{name: "detail", typ: gqlStringReq}}},
	{name: gqlDependency, fields: []gqlFieldDef{{name: "dependencyName", typ: gqlStringReq}, {name: "path", typ: gqlStringsReq}}},
	{name: gqlScmError, fields: []gqlFieldDef{{name: "message", typ: gqlStringReq}}},
}

func gqlTypeOf(name string) (gqlTypeDef, bool) {
	for _, t := range gqlSchema {
		if t.name == name {
			return t, true
		}
	}
	return gqlTypeDef{}, false
}

func gqlFieldOf(typ, field string) (gqlFieldDef, bool) {
	t, _ := gqlTypeOf(typ)
	for _, f := range t.fields {
		if f.name == field {
			return f, true
		}
	}
	return gqlFieldDef{}, false
}

func gqlSDL() string {
	var b strings.Builder
	b.WriteString("schema {\n  query: Query\n}\n")
	for _, t := range gqlSchema {
		b.WriteString("\n")
		if len(t.union) > 0 {
			fmt.Fprintf(&b, "union %s = %s\n", t.name, strings.Join(t.union, " | "))
			continue
		}
		fmt.Fprintf(&b, "type %s {\n", t.name)
		for _, f := range t.fields {
			args := ""
			if len(f.args) > 0 {
				parts := make([]string, len(f.args))
				for i, a := range f.args {
					parts[i] = a.name + ": " + a.typ
				}
				args = "(" + strings.Join(parts, ", ") + ")"
			}
			fmt.Fprintf(&b, "  %s%s: %s\n", f.name, args, f.typ)
		}
		b.WriteString("}\n")
	}
	return b.String()
}
