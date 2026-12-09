package boundary_test

import (
	"reflect"
	"testing"

	"github.com/versatile-sh/shinsoku/core/boundary"
	"github.com/versatile-sh/shinsoku/port"
)

const source = `import { x } from "../../b/src/index";
import lodash from "lodash";
import { y } from "d";
import fs from "node:fs";
import path from "path";
import type { FC } from "react";
import type { Q } from "zod";
// @boundaries-ignore testing
import { z } from "express";
const s = "import nope from 'nope'";
// import commented from "commented";
const r = require("left-pad");
const dyn = await import("chalk");
export { w } from "./local";
export * from "../../c/src/thing";
import b from "b";
import bsub from "b/sub/path";
import "side-effect";
import x2 from "@scope/pkg/deep";
const re = /["'` + "`" + `]import "regex"/g, half = 1 / 2;
const t = ` + "`${import.meta.url} import \"tpl\" ${`nested ${'x'}`}`" + `;
export const later = 1;
export type { T } from "./types";
import json = require("legacy");
/* @boundaries-ignore */ const lazy = require("ignored-inline");
`

func TestScanFindsEveryImportFormAndNothingInStringsCommentsOrRegexps(t *testing.T) {
	got := boundary.Scan([]byte(source))
	want := []boundary.Import{
		{Spec: "../../b/src/index", Line: 1}, {Spec: "lodash", Line: 2}, {Spec: "d", Line: 3}, {Spec: "node:fs", Line: 4},
		{Spec: "path", Line: 5}, {Spec: "react", Line: 6, Type: true}, {Spec: "zod", Line: 7, Type: true},
		{Spec: "express", Line: 9, Ignored: true}, {Spec: "left-pad", Line: 12}, {Spec: "chalk", Line: 13},
		{Spec: "./local", Line: 14}, {Spec: "../../c/src/thing", Line: 15}, {Spec: "b", Line: 16}, {Spec: "b/sub/path", Line: 17},
		{Spec: "side-effect", Line: 18}, {Spec: "@scope/pkg/deep", Line: 19}, {Spec: "./types", Line: 23, Type: true},
		{Spec: "legacy", Line: 24}, {Spec: "ignored-inline", Line: 25, Ignored: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("scan\n got %+v\nwant %+v", got, want)
	}
}

func TestCheckImportsFlagsWhatLeavesThePackageAndWhatIsUndeclared(t *testing.T) {
	p := boundary.Package{Name: "a", Dir: "packages/a", Declared: []string{"@types/react", "b", "lodash"}, Aliases: []boundary.Alias{{Pattern: "@/*", Target: "packages/a/src/*"}, {Pattern: "~shared", Target: "packages/shared/index.ts"}}}
	imports := append(boundary.Scan([]byte(source)), boundary.Import{Spec: "@/util", Line: 30}, boundary.Import{Spec: "~shared", Line: 31}, boundary.Import{Spec: "#internal", Line: 32}, boundary.Import{Spec: "fs/promises", Line: 33}, boundary.Import{Spec: "@scope/x", Line: 34, Type: true})
	var got []string
	for _, v := range boundary.CheckImports(p, "packages/a/src/index.ts", imports, []string{"implicit"}) {
		got = append(got, v.Kind+" "+v.Import+" "+v.Target+v.Other)
	}
	want := []string{
		"outside-package ../../b/src/index packages/b/src/index",
		"undeclared-dependency d d",
		"undeclared-dependency zod zod",
		"undeclared-dependency left-pad left-pad",
		"undeclared-dependency chalk chalk",
		"outside-package ../../c/src/thing packages/c/src/thing",
		"undeclared-dependency side-effect side-effect",
		"undeclared-dependency @scope/pkg/deep @scope/pkg",
		"undeclared-dependency legacy legacy",
		"outside-package ~shared packages/shared/index.ts",
		"undeclared-dependency @scope/x @scope/x",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("violations\n got %q\nwant %q", got, want)
	}
	p.Declared = append(p.Declared, "@types/scope__x")
	if v := boundary.CheckImports(p, "packages/a/src/index.ts", []boundary.Import{{Spec: "@scope/x", Type: true}}, nil); len(v) != 0 {
		t.Errorf("a type import of a package with declared types: %+v", v)
	}
}

func TestCheckTagsFollowsEdgesTransitivelyBothWays(t *testing.T) {
	w := port.Workspace{Packages: []port.Package{
		{Name: "a", Dir: "packages/a", Deps: []string{"b"}},
		{Name: "b", Dir: "packages/b", Deps: []string{"c"}},
		{Name: "c", Dir: "packages/c"},
		{Name: "d", Dir: "packages/d"},
		{Name: "web", Dir: "apps/web", Deps: []string{"a"}},
	}}
	tags := map[string][]string{"web": {"public"}, "b": {"public"}, "c": {"internal"}}
	rules := boundary.Rules{Tags: map[string]boundary.TagRules{
		"public":   {Dependencies: boundary.Permissions{Deny: []string{"internal"}}},
		"internal": {Dependents: boundary.Permissions{Allow: []string{"public"}, HasAllow: true}},
	}}
	got := boundary.CheckTags(w, tags, rules)
	want := []boundary.Violation{
		{Kind: boundary.TagDenied, Package: "b", Other: "c", Rule: "dependencies", Tag: "public", Matched: "internal", Path: []string{"b", "c"}},
		{Kind: boundary.TagNotAllowed, Package: "c", Other: "a", Rule: "dependents", Tag: "internal", Path: []string{"a", "b", "c"}},
		{Kind: boundary.TagDenied, Package: "web", Other: "c", Rule: "dependencies", Tag: "public", Matched: "internal", Path: []string{"web", "a", "b", "c"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tags\n got %+v\nwant %+v", got, want)
	}
	rules.Tags["public"] = boundary.TagRules{Dependencies: boundary.Permissions{Deny: []string{"d"}}}
	w.Packages[4].Deps = []string{"a", "d"}
	got = boundary.CheckTags(w, tags, boundary.Rules{Tags: map[string]boundary.TagRules{"public": rules.Tags["public"]}})
	if len(got) != 1 || got[0].Package != "web" || got[0].Matched != "d" || got[0].Other != "d" {
		t.Errorf("a package name in deny: %+v", got)
	}
}

func TestScanCountsLinesAndCommentsTheWayTurborepoDoes(t *testing.T) {
	src := "const a = `one \\\ntwo`;\n" +
		"import { k } from \"kept\";\n" +
		"call(); // @boundaries-ignore trails a statement\n" +
		"import { r } from \"silenced\";\n" +
		"const b = `${ /* } */ 1 } ${ /}/.test(s) } ${ x // }\n}`;\n" +
		"import { e } from \"after-expression\";\n"
	got := boundary.Scan([]byte(src))
	want := []boundary.Import{{Spec: "kept", Line: 3}, {Spec: "silenced", Line: 5, Ignored: true}, {Spec: "after-expression", Line: 8}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("scan\n got %+v\nwant %+v", got, want)
	}
}

func TestAnAliasResolvesThroughItsLongestMatchingPrefix(t *testing.T) {
	aliases := []boundary.Alias{{Pattern: "@/*", Target: "packages/a/src/*"}, {Pattern: "@/legacy/*", Target: "packages/legacy/*"}}
	for _, order := range [][]boundary.Alias{aliases, {aliases[1], aliases[0]}} {
		p := boundary.Package{Name: "a", Dir: "packages/a", Aliases: order}
		got := boundary.CheckImports(p, "packages/a/src/index.ts", []boundary.Import{{Spec: "@/legacy/x", Line: 1}, {Spec: "@/util", Line: 2}}, nil)
		if len(got) != 1 || got[0].Kind != boundary.OutsidePackage || got[0].Target != "packages/legacy/x" {
			t.Errorf("aliases %v: %+v", order, got)
		}
	}
}
