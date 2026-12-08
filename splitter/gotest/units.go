package gotest

import (
	"slices"

	"github.com/versatile-sh/shinsoku/split/gotest"
)

func units(sh gotest.Shard) []string {
	return slices.Clone(sh.Packages)
}
