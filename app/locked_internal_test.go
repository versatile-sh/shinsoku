package app

import (
	"context"
	"errors"
	"testing"

	"github.com/versatile-sh/shinsoku/core/filter"
	"github.com/versatile-sh/shinsoku/gitrepo"
	"github.com/versatile-sh/shinsoku/port"
)

func TestACancelledLockfileComparisonReturnsTheContextError(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	env := Env{Dir: t.TempDir(), Registry: Registry{Repo: gitrepo.Repo{}}}
	w := port.Workspace{Manager: "npm", Packages: []port.Package{{Name: "a", Dir: "packages/a"}}}
	got, err := lockedPackages(ctx, env, w)(filter.Range{From: "main"}, []string{"package-lock.json"})
	if !errors.Is(err, context.Canceled) || got != nil {
		t.Fatalf("got %v, err %v; want no packages and context.Canceled", got, err)
	}
}
