package cache_test

import (
	"slices"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/port"
)

func TestParseSourcesReadsRwRAndWAndRefusesTheRest(t *testing.T) {
	rw, r, w := cache.Access{Read: true, Write: true}, cache.Access{Read: true}, cache.Access{Write: true}
	for in, want := range map[string]cache.Sources{
		"local:rw":           {Local: rw},
		"local:r":            {Local: r},
		"local:w,remote:r":   {Local: w, Remote: r},
		"remote:rw,local:r":  {Local: r, Remote: rw},
		"local:":             {},
		"":                   {},
		"local:rw,remote:":   {Local: rw},
		" local:r , remote ": {Local: r},
	} {
		got, err := cache.ParseSources(in)
		if err != nil || got != want {
			t.Errorf("%q: %+v %v, want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"local:x", "disk:rw", "local:rw,local:r", "local:RW", "rw"} {
		if _, err := cache.ParseSources(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestParseSizeAndAge(t *testing.T) {
	for in, want := range map[string]int64{"1": 1, "10kb": 10 << 10, "512MB": 512 << 20, "10gb": 10 << 30, "1.5g": 3 << 29, "2 TiB": 2 << 40} {
		if got, err := cache.ParseSize(in); err != nil || got != want {
			t.Errorf("size %q: %d %v, want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "0", "-1gb", "ten", "5xb"} {
		if _, err := cache.ParseSize(bad); err == nil {
			t.Errorf("size %q was accepted", bad)
		}
	}
	for in, want := range map[string]time.Duration{"12h": 12 * time.Hour, "7d": 7 * 24 * time.Hour, "2w": 14 * 24 * time.Hour, "90m": 90 * time.Minute} {
		if got, err := cache.ParseAge(in); err != nil || got != want {
			t.Errorf("age %q: %v %v, want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "0d", "x", "-1h"} {
		if _, err := cache.ParseAge(bad); err == nil {
			t.Errorf("age %q was accepted", bad)
		}
	}
}

func TestEvictDropsOldEntriesThenTheOldestUntilTheRestFits(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return now.Add(-time.Duration(h) * time.Hour) }
	items := []port.CacheItem{
		{Key: "a", Bytes: 10, Time: at(100)},
		{Key: "b", Bytes: 10, Time: at(30)},
		{Key: "c", Bytes: 10, Time: at(20)},
		{Key: "d", Bytes: 10, Time: at(1)},
	}
	for name, c := range map[string]struct {
		age  time.Duration
		size int64
		keep map[string]bool
		want []string
	}{
		"no limits":         {0, 0, nil, nil},
		"age":               {24 * time.Hour, 0, nil, []string{"a", "b"}},
		"size keeps newest": {0, 20, nil, []string{"a", "b"}},
		"age then size":     {50 * time.Hour, 20, nil, []string{"a", "b"}},
		"kept is never cut": {24 * time.Hour, 10, map[string]bool{"a": true}, []string{"b", "c", "d"}},
		"fits":              {0, 40, nil, nil},
	} {
		got := cache.Evict(items, now, c.age, c.size, c.keep)
		slices.Sort(got)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
