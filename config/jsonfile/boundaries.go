package jsonfile

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/versatile-sh/shinsoku/core/boundary"
)

const boundariesFix = "boundaries takes tags (each with dependencies and dependents, each with allow and deny) and implicitDependencies"

// Boundaries reads the boundaries key of a root shinsoku.json, turbo.json or turbo.jsonc; without the key there are no rules.
func Boundaries(data []byte) (boundary.Rules, error) {
	data, err := stripJSONC(data)
	if err != nil {
		return boundary.Rules{}, err
	}
	top, _, err := object(data, "the file", nil, "")
	if err != nil {
		return boundary.Rules{}, err
	}
	return boundariesOf(top["boundaries"])
}

// PackageTags reads the tags of a package turbo.json or turbo.jsonc: the labels its boundaries rules match.
func PackageTags(data []byte) ([]string, error) {
	data, err := stripJSONC(data)
	if err != nil {
		return nil, err
	}
	top, _, err := object(data, "the file", nil, "")
	if err != nil {
		return nil, err
	}
	var tags []string
	if err := decode(top["tags"], &tags, "tags", "a list of strings"); err != nil {
		return nil, err
	}
	return tags, nil
}

// JSONC turns JSON with comments, trailing commas and a byte order mark into plain JSON.
func JSONC(data []byte) ([]byte, error) { return stripJSONC(data) }

func boundariesOf(raw json.RawMessage) (boundary.Rules, error) {
	var r boundary.Rules
	if raw == nil {
		return r, nil
	}
	top, _, err := object(raw, "boundaries", []string{"tags", "implicitDependencies", "dependencies", "dependents"}, boundariesFix)
	if err != nil {
		return r, err
	}
	if err := decode(top["implicitDependencies"], &r.Implicit, "boundaries implicitDependencies", "a list of package names"); err != nil {
		return r, err
	}
	for _, k := range []string{"dependencies", "dependents"} {
		if _, err := permissions(top[k], "boundaries "+k); err != nil {
			return r, err
		}
	}
	if top["tags"] == nil {
		return r, nil
	}
	tags, order, err := object(top["tags"], "boundaries tags", nil, "")
	if err != nil {
		return r, err
	}
	r.Tags = map[string]boundary.TagRules{}
	for _, tag := range order {
		where := fmt.Sprintf("boundaries tag %q", tag)
		rule, _, err := object(tags[tag], where, []string{"dependencies", "dependents"}, "a tag takes dependencies and dependents")
		if err != nil {
			return r, err
		}
		var tr boundary.TagRules
		if tr.Dependencies, err = permissions(rule["dependencies"], where+" dependencies"); err != nil {
			return r, err
		}
		if tr.Dependents, err = permissions(rule["dependents"], where+" dependents"); err != nil {
			return r, err
		}
		r.Tags[tag] = tr
	}
	return r, nil
}

func permissions(raw json.RawMessage, where string) (boundary.Permissions, error) {
	var p boundary.Permissions
	if raw == nil || string(raw) == "null" {
		return p, nil
	}
	fields, _, err := object(raw, where, []string{"allow", "deny"}, "it takes allow and deny, each a list of tags or package names")
	if err != nil {
		return p, err
	}
	if err := decode(fields["allow"], &p.Allow, where+" allow", "a list of tags or package names"); err != nil {
		return p, err
	}
	if err := decode(fields["deny"], &p.Deny, where+" deny", "a list of tags or package names"); err != nil {
		return p, err
	}
	p.HasAllow = fields["allow"] != nil && string(fields["allow"]) != "null"
	if p.Allow == nil && p.HasAllow {
		p.Allow = []string{}
	}
	slices.Sort(p.Deny)
	return p, nil
}
