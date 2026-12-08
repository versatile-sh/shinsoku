package lockfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
)

type member struct {
	key string
	raw json.RawMessage
}

func members(raw []byte) ([]member, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if tok != json.Delim('{') {
		return nil, errors.New("is not a JSON object")
	}
	var out []member
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := tok.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		out = append(out, member{key: key, raw: v})
	}
	return out, nil
}

func quoteKey(b *bytes.Buffer, key string) {
	enc := json.NewEncoder(b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(key)
	b.Truncate(b.Len() - 1)
}

func compactObject(ms []member) ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range ms {
		if i > 0 {
			b.WriteByte(',')
		}
		quoteKey(&b, m.key)
		b.WriteByte(':')
		if err := json.Compact(&b, m.raw); err != nil {
			return nil, err
		}
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func indentObject(ms []member) ([]byte, error) {
	compact, err := compactObject(ms)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := json.Indent(&b, compact, "", "  "); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func dropJSONDeps(data []byte, names map[string]bool) ([]byte, bool, error) {
	ms, err := members(data)
	if err != nil {
		return nil, false, err
	}
	changed := false
	var out []member
	for _, m := range ms {
		if !slices.Contains(depGroups, m.key) {
			out = append(out, m)
			continue
		}
		deps, err := members(m.raw)
		if err != nil {
			out = append(out, m)
			continue
		}
		var kept []member
		for _, d := range deps {
			if names[d.key] {
				changed = true
				continue
			}
			kept = append(kept, d)
		}
		if len(kept) == 0 {
			continue
		}
		raw, err := compactObject(kept)
		if err != nil {
			return nil, false, err
		}
		out = append(out, member{key: m.key, raw: raw})
	}
	if !changed {
		return data, false, nil
	}
	edited, err := indentObject(out)
	return edited, true, err
}

func dropNestedJSON(data []byte, at []string, names map[string]bool) ([]byte, bool, error) {
	ms, err := members(data)
	if err != nil {
		return nil, false, err
	}
	changed := false
	for i, m := range ms {
		if m.key != at[0] {
			continue
		}
		var raw []byte
		var sub bool
		if len(at) > 1 {
			raw, sub, err = dropNestedJSON(m.raw, at[1:], names)
		} else {
			raw, sub, err = dropKeys(m.raw, names)
		}
		if err != nil {
			return nil, false, err
		}
		if sub {
			ms[i].raw, changed = raw, true
		}
	}
	if !changed {
		return data, false, nil
	}
	out, err := indentObject(ms)
	return out, true, err
}

func dropKeys(raw []byte, names map[string]bool) ([]byte, bool, error) {
	ms, err := members(raw)
	if err != nil {
		return nil, false, err
	}
	kept := slices.DeleteFunc(ms, func(m member) bool { return names[m.key] })
	if len(kept) == len(ms) {
		return raw, false, nil
	}
	out, err := compactObject(kept)
	return out, true, err
}

func pruneNPM(data []byte, s selection) ([]byte, error) {
	top, err := members(data)
	if err != nil {
		return nil, err
	}
	var out []member
	for _, m := range top {
		switch m.key {
		case "dependencies":
			continue
		case "packages":
			raw, err := npmPackages(m.raw, s)
			if err != nil {
				return nil, err
			}
			m.raw = raw
		}
		out = append(out, m)
	}
	body, err := indentObject(out)
	if err != nil {
		return nil, err
	}
	return append(body, '\n'), nil
}

func npmPackages(raw []byte, s selection) ([]byte, error) {
	pkgs, err := members(raw)
	if err != nil {
		return nil, err
	}
	var kept []member
	for _, m := range pkgs {
		dir := m.key
		if dir == "" {
			dir = "."
		}
		switch {
		case s.dirs[dir]:
			if drop := s.drop[dir]; len(drop) > 0 {
				edited, _, err := dropJSONDeps(m.raw, drop)
				if err != nil {
					return nil, err
				}
				m.raw = edited
			}
		case s.keys[m.key]:
		case npmLinkTo(m.raw, s.dirs):
		default:
			continue
		}
		kept = append(kept, m)
	}
	return compactObject(kept)
}

func npmLinkTo(raw []byte, dirs map[string]bool) bool {
	var p struct {
		Resolved string `json:"resolved"`
		Link     bool   `json:"link"`
	}
	return json.Unmarshal(raw, &p) == nil && p.Link && dirs[p.Resolved]
}
