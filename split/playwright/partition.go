package playwright

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

type piece struct {
	key  string
	cost time.Duration
	ids  []string
}

type bin struct {
	ids  []string
	cost time.Duration
	n    int
}

func piecesOf(tests []Test, times Times, level string) ([]piece, time.Duration, error) {
	known := make([]time.Duration, 0, len(times))
	have := make(map[string]bool, len(times))
	for _, test := range tests {
		d, ok := times[test.ID]
		if !ok {
			continue
		}
		if d < 0 {
			return nil, 0, fmt.Errorf("%w: negative duration for %s", ErrInvalidInput, test.ID)
		}
		known = append(known, d)
		have[test.ID] = true
	}
	mid := median(known)
	costOf := func(id string) time.Duration {
		if have[id] {
			return times[id]
		}
		return mid
	}
	if level == LevelTest {
		out := make([]piece, len(tests))
		for i, test := range tests {
			out[i] = piece{key: test.ID, cost: costOf(test.ID), ids: []string{test.ID}}
		}
		return out, mid, nil
	}
	var order []string
	groups := map[string]*piece{}
	for _, test := range tests {
		key := test.Project + "\x00" + test.File
		g := groups[key]
		if g == nil {
			g = &piece{key: key}
			groups[key] = g
			order = append(order, key)
		}
		g.cost += costOf(test.ID)
		g.ids = append(g.ids, test.ID)
	}
	out := make([]piece, len(order))
	for i, key := range order {
		out[i] = *groups[key]
		out[i].ids = slices.Clone(groups[key].ids)
	}
	return out, mid, nil
}

func median(known []time.Duration) time.Duration {
	if len(known) == 0 {
		return 0
	}
	slices.Sort(known)
	mid := len(known) / 2
	if len(known)%2 == 1 {
		return known[mid]
	}
	return known[mid-1] + (known[mid]-known[mid-1])/2
}

func partition(parts []piece, n int) []bin {
	slices.SortFunc(parts, func(a, b piece) int {
		if a.cost != b.cost {
			if a.cost > b.cost {
				return -1
			}
			return 1
		}
		return strings.Compare(a.key, b.key)
	})
	bins := make([]bin, n)
	for _, part := range parts {
		i := lightest(bins)
		bins[i].ids = slices.Concat(bins[i].ids, part.ids)
		bins[i].cost += part.cost
		bins[i].n += len(part.ids)
	}
	for i := range bins {
		slices.Sort(bins[i].ids)
	}
	return bins
}

func lightest(bins []bin) int {
	best := 0
	for i := 1; i < len(bins); i++ {
		switch {
		case bins[i].cost < bins[best].cost:
			best = i
		case bins[i].cost == bins[best].cost && bins[i].n < bins[best].n:
			best = i
		}
	}
	return best
}
