package app_test

import (
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

func TestCacheServeRefusesALimitThatIsNotASize(t *testing.T) {
	for _, flag := range []string{"--max-upload=lots", "--max-store=0", "--max-store=-1mb"} {
		r := cli(t, newEnv(t, t.TempDir()), "cache", "serve", "--dir=store", flag)
		if r.code != app.ExitUsage || !strings.Contains(r.stderr, "a size such as") {
			t.Fatalf("%s: %d %s", flag, r.code, r.stderr)
		}
	}
}
