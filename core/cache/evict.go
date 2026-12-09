package cache

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/versatile-sh/shinsoku/port"
)

// Access is what a cache source may do: read, write, both or nothing.
type Access struct {
	Read  bool
	Write bool
}

// Sources are the accesses a run has to the local and remote caches.
type Sources struct {
	Local  Access
	Remote Access
}

// DefaultSources is the access without a flag: the local cache both ways.
var DefaultSources = Sources{Local: Access{Read: true, Write: true}}

// ParseSources reads a --cache value such as local:rw,remote:r. A source takes rw, r, w or nothing; an empty value turns every source off.
func ParseSources(s string) (Sources, error) {
	var out Sources
	if strings.TrimSpace(s) == "" {
		return out, nil
	}
	seen := map[string]bool{}
	for _, item := range strings.Split(s, ",") {
		name, perm, _ := strings.Cut(strings.TrimSpace(item), ":")
		var acc Access
		switch perm {
		case "rw":
			acc = Access{Read: true, Write: true}
		case "r":
			acc.Read = true
		case "w":
			acc.Write = true
		case "":
		default:
			return Sources{}, fmt.Errorf("--cache %q: %q is not rw, r or w", s, perm)
		}
		if seen[name] {
			return Sources{}, fmt.Errorf("--cache %q: %q is listed twice", s, name)
		}
		seen[name] = true
		switch name {
		case "local":
			out.Local = acc
		case "remote":
			out.Remote = acc
		default:
			return Sources{}, fmt.Errorf("--cache %q: %q is not local or remote", s, name)
		}
	}
	return out, nil
}

// ParseSize reads a size such as 512mb, 10gb or 1.5GiB, in powers of 1024; a bare number is bytes.
func ParseSize(s string) (int64, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	i := strings.IndexFunc(t, func(r rune) bool { return !unicode.IsDigit(r) && r != '.' })
	num, unit := t, ""
	if i >= 0 {
		num, unit = t[:i], strings.TrimSpace(t[i:])
	}
	mult := map[string]float64{"": 1, "b": 1, "k": 1 << 10, "kb": 1 << 10, "kib": 1 << 10, "m": 1 << 20, "mb": 1 << 20, "mib": 1 << 20, "g": 1 << 30, "gb": 1 << 30, "gib": 1 << 30, "t": 1 << 40, "tb": 1 << 40, "tib": 1 << 40}[unit]
	n, err := strconv.ParseFloat(num, 64)
	if err != nil || mult == 0 || n <= 0 {
		return 0, fmt.Errorf("%q is not a size such as 512mb or 10gb", s)
	}
	return int64(n * mult), nil
}

// ParseAge reads an age such as 12h, 7d or 2w, or any Go duration.
func ParseAge(s string) (time.Duration, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	for suffix, unit := range map[string]time.Duration{"d": 24 * time.Hour, "w": 7 * 24 * time.Hour} {
		if num, ok := strings.CutSuffix(t, suffix); ok {
			n, err := strconv.ParseFloat(num, 64)
			if err != nil || n <= 0 {
				return 0, fmt.Errorf("%q is not an age such as 12h or 7d", s)
			}
			return time.Duration(n * float64(unit)), nil
		}
	}
	d, err := time.ParseDuration(t)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%q is not an age such as 12h or 7d", s)
	}
	return d, nil
}

// Evict returns the keys to delete: every entry older than maxAge, then the oldest of the rest until the total fits in maxSize.
// A zero limit is off, and a key in keep is never chosen.
func Evict(items []port.CacheItem, now time.Time, maxAge time.Duration, maxSize int64, keep map[string]bool) []string {
	var out []string
	var rest []port.CacheItem
	var total int64
	for _, it := range items {
		if maxAge > 0 && !keep[it.Key] && now.Sub(it.Time) > maxAge {
			out = append(out, it.Key)
			continue
		}
		rest = append(rest, it)
		total += it.Bytes
	}
	if maxSize <= 0 || total <= maxSize {
		return out
	}
	slices.SortFunc(rest, func(a, b port.CacheItem) int {
		if c := a.Time.Compare(b.Time); c != 0 {
			return c
		}
		return strings.Compare(a.Key, b.Key)
	})
	for _, it := range rest {
		if total <= maxSize {
			break
		}
		if keep[it.Key] {
			continue
		}
		out = append(out, it.Key)
		total -= it.Bytes
	}
	return out
}
