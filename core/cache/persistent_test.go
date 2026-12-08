package cache_test

import (
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/port"
)

func TestAPersistentTaskIsNeverCacheable(t *testing.T) {
	step := port.Step{ID: "dev", Run: []string{"serve"}, Persistent: true, Inputs: []string{"src/**"}, OutputsSet: true}
	g := port.Gate{Name: "check", Steps: []port.Step{step}}
	if why := cache.Uncacheable(g, step, true, nil); !strings.Contains(why, "persistent") {
		t.Fatalf("reason %q", why)
	}
}
