package cache_test

import (
	"testing"

	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

func TestCheckAgreesOnStatusAndExit(t *testing.T) {
	entry := port.CacheEntry{Status: schema.StatusPassed, ExitCode: 0}
	verdict, reason, differ := cache.Check(entry, cache.Real{Status: schema.StatusPassed, ExitCode: 0})
	if verdict != schema.VerdictAgree || reason != "" || differ != nil {
		t.Fatalf("agree: %s %q %v", verdict, reason, differ)
	}
	verdict, _, _ = cache.Check(entry, cache.Real{Status: schema.StatusFailed, ExitCode: 1})
	if verdict != schema.VerdictMiss {
		t.Fatalf("failed run: %s", verdict)
	}
	verdict, _, _ = cache.Check(entry, cache.Real{Status: schema.StatusPassed, ExitCode: 2})
	if verdict != schema.VerdictMiss {
		t.Fatalf("exit differs: %s", verdict)
	}
	verdict, _, _ = cache.Check(entry, cache.Real{Status: schema.StatusTimedOut})
	if verdict != schema.VerdictUnproven {
		t.Fatalf("timeout: %s", verdict)
	}
}
