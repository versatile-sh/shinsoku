//go:build !race

package timing

import (
	"slices"
	"testing"
	"time"
)

func TestEstimate10000Under5ms(t *testing.T) {
	f, names := manyUnits(10000)
	elapsed := make([]time.Duration, 5)
	for i := range elapsed {
		start := time.Now()
		var total time.Duration
		for _, name := range names {
			d, ok := f.Estimate(name)
			if !ok {
				t.Fatal("unknown")
			}
			total += d
		}
		if total == 0 {
			t.Fatal("zero")
		}
		elapsed[i] = time.Since(start)
	}
	slices.Sort(elapsed)
	if elapsed[len(elapsed)/2] > 5*time.Millisecond {
		t.Fatalf("median %s over 5ms (%v)", elapsed[2], elapsed)
	}
}
