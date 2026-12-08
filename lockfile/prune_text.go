package lockfile

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

type kid struct {
	lead []string
	body []string
	key  string
}

func segment(lines []string, starts func(string) bool) ([]string, []kid, []string) {
	var head, pending []string
	var kids []kid
	for _, ln := range lines {
		switch {
		case strings.TrimSpace(ln) == "":
			pending = append(pending, ln)
		case starts(ln):
			kids = append(kids, kid{lead: pending, body: []string{ln}, key: lineKey(ln)})
			pending = nil
		case len(kids) == 0:
			head = append(head, pending...)
			head = append(head, ln)
			pending = nil
		default:
			k := &kids[len(kids)-1]
			k.body = append(k.body, pending...)
			k.body = append(k.body, ln)
			pending = nil
		}
	}
	return head, kids, pending
}

func emitKids(b *strings.Builder, all, kept []kid) {
	for i, k := range kept {
		lead := k.lead
		if i == 0 && len(all) > 0 {
			lead = all[0].lead
		}
		for _, ln := range lead {
			b.WriteString(ln)
		}
		for _, ln := range k.body {
			b.WriteString(ln)
		}
	}
}

func splitLines(data []byte) []string {
	lines := strings.SplitAfter(string(data), "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	return lines
}

func writeLines(b *strings.Builder, lines []string) {
	for _, ln := range lines {
		b.WriteString(ln)
	}
}

func inlineEmpty(line string) string {
	trimmed := strings.TrimRight(line, "\r\n")
	return trimmed + " {}" + line[len(trimmed):]
}

type pnpmPatches struct {
	kept    []string
	dropped map[string]bool
}

func prunePNPM(data []byte, s selection, patchUsed func(key string) bool) ([]byte, pnpmPatches, error) {
	patches := pnpmPatches{dropped: map[string]bool{}}
	bases := map[string]bool{}
	for k := range s.keys {
		bases[k] = true
		if i := strings.IndexByte(k, '('); i >= 0 {
			bases[k[:i]] = true
		}
	}
	lines := splitLines(data)
	var b strings.Builder
	for i := 0; i < len(lines); {
		j := i + 1
		for j < len(lines) && (strings.TrimSpace(lines[j]) == "" || lineIndent(lines[j]) > 0) {
			j++
		}
		head, section := lines[i], lines[i+1:j]
		i = j
		name := lineKey(head)
		if lineIndent(head) != 0 || (name != "importers" && name != "packages" && name != "snapshots" && name != "patchedDependencies") {
			b.WriteString(head)
			writeLines(&b, section)
			continue
		}
		pre, kids, tail := segment(section, func(ln string) bool { return lineIndent(ln) == 2 })
		var kept []kid
		for _, k := range kids {
			key := strings.TrimPrefix(k.key, "/")
			switch name {
			case "patchedDependencies":
				if !patchUsed(k.key) {
					patches.dropped[k.key] = true
					continue
				}
				if p := pnpmPatchPath(k.body); p != "" {
					patches.kept = append(patches.kept, p)
				}
			case "importers":
				if !s.dirs[k.key] {
					continue
				}
				if body, changed := dropNested(k.body, 4, s.drop[k.key]); changed {
					if len(body) == 1 {
						body[0] = inlineEmpty(body[0])
					}
					k.body = body
				}
			case "packages":
				if !bases[key] {
					continue
				}
			default:
				if !s.keys[key] {
					continue
				}
			}
			kept = append(kept, k)
		}
		if len(kids) > 0 && len(kept) == 0 {
			if name == "patchedDependencies" {
				continue
			}
			head = inlineEmpty(head)
		}
		b.WriteString(head)
		writeLines(&b, pre)
		emitKids(&b, kids, kept)
		writeLines(&b, tail)
	}
	return []byte(b.String()), patches, nil
}

func pnpmPatchPath(body []string) string {
	if len(body) == 1 {
		_, v, _ := splitYAMLKey(strings.TrimSpace(body[0]))
		if flow, err := parseFlowMap(v); err == nil {
			p, _ := flow.get("path")
			return p.s
		}
		return unquoteScalar(v)
	}
	for _, ln := range body[1:] {
		if lineKey(ln) == "path" {
			_, v, _ := splitYAMLKey(strings.TrimSpace(ln))
			return unquoteScalar(v)
		}
	}
	return ""
}

func pruneBun(data []byte, s selection) ([]byte, error) {
	lines := splitLines(data)
	var b strings.Builder
	for i := 0; i < len(lines); {
		ln := lines[i]
		name := lineKey(ln)
		if lineIndent(ln) != 2 || (name != "workspaces" && name != "packages") || !strings.HasSuffix(strings.TrimSpace(ln), "{") {
			b.WriteString(ln)
			i++
			continue
		}
		j := i + 1
		for j < len(lines) && !(lineIndent(lines[j]) == 2 && strings.HasPrefix(strings.TrimSpace(lines[j]), "}")) {
			j++
		}
		pre, kids, tail := segment(lines[i+1:j], func(l string) bool {
			return lineIndent(l) == 4 && strings.HasPrefix(strings.TrimSpace(l), "\"")
		})
		var kept []kid
		for _, k := range kids {
			if name == "workspaces" {
				dir := k.key
				if dir == "" {
					dir = "."
				}
				if !s.dirs[dir] {
					continue
				}
				if body, changed := dropNested(k.body, 6, s.drop[dir]); changed {
					k.body = body
				}
			} else if !s.keys[k.key] && !s.dirs[bunWorkspaceDir(k.body[0])] {
				continue
			}
			kept = append(kept, k)
		}
		b.WriteString(ln)
		writeLines(&b, pre)
		emitKids(&b, kids, kept)
		writeLines(&b, tail)
		i = j
	}
	return []byte(b.String()), nil
}

func bunWorkspaceDir(line string) string {
	const mark = "@workspace:"
	i := strings.Index(line, mark)
	if i < 0 {
		return ""
	}
	rest := line[i+len(mark):]
	if j := strings.IndexByte(rest, '"'); j >= 0 {
		return rest[:j]
	}
	return ""
}

func pruneYarn(data []byte, s selection, berry bool) ([]byte, error) {
	head, kids, tail := segment(splitLines(data), func(ln string) bool {
		return lineIndent(ln) == 0 && !strings.HasPrefix(ln, "#")
	})
	var kept []kid
	reordered := false
	for _, k := range kids {
		first := strings.TrimRight(k.body[0], "\r\n")
		key := strings.TrimSuffix(strings.TrimSpace(first), ":")
		descs := splitDescs(key)
		if berry {
			descs = berryDescs(key)
		}
		if berry && slices.Equal(descs, []string{"__metadata"}) {
			kept = append(kept, k)
			continue
		}
		self := ""
		if berry {
			self = berryResolution(k.body)
			if i := strings.Index(self, "@workspace:"); i >= 0 {
				dir := self[i+len("@workspace:"):]
				if !s.dirs[dir] {
					continue
				}
				if body, changed := dropNested(k.body, 2, s.drop[dir]); changed {
					k.body = body
				}
			}
		}
		var use []string
		for _, d := range descs {
			if s.descs[d] || (d == self && strings.Contains(self, "@workspace:")) {
				use = append(use, d)
			}
		}
		if len(use) == 0 {
			continue
		}
		if len(use) < len(descs) {
			slices.Sort(use)
			k.body = append([]string{yarnKeyLine(use, first, berry) + k.body[0][len(first):]}, k.body[1:]...)
			reordered = true
		}
		k.key = strings.Join(use, ", ")
		kept = append(kept, k)
	}
	if reordered {
		slices.SortStableFunc(kept, func(a, b kid) int {
			if a.key == "__metadata" || b.key == "__metadata" {
				return boolOrder(a.key == "__metadata", b.key == "__metadata")
			}
			return strings.Compare(a.key, b.key)
		})
	}
	var b strings.Builder
	writeLines(&b, head)
	emitKids(&b, kids, kept)
	writeLines(&b, tail)
	return []byte(b.String()), nil
}

func boolOrder(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

func berryResolution(body []string) string {
	for _, ln := range body[1:] {
		if lineIndent(ln) == 2 && lineKey(ln) == "resolution" {
			_, v, _ := splitYAMLKey(strings.TrimSpace(ln))
			return unquoteScalar(v)
		}
	}
	return ""
}

var yarnBare = regexp.MustCompile(`^[a-zA-Z][^:\s\\",\[\]]*$`)

func yarnKeyLine(descs []string, original string, berry bool) string {
	if berry {
		joined := strings.Join(descs, ", ")
		if strings.HasPrefix(original, "\"") {
			q, _ := json.Marshal(joined)
			return string(q) + ":"
		}
		return joined + ":"
	}
	parts := make([]string, len(descs))
	for i, d := range descs {
		parts[i] = d
		if !yarnBare.MatchString(d) || strings.HasPrefix(d, "true") || strings.HasPrefix(d, "false") {
			q, _ := json.Marshal(d)
			parts[i] = string(q)
		}
	}
	return strings.Join(parts, ", ") + ":"
}
