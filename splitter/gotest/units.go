package gotest

import (
	"slices"

	"github.com/versatile-sh/shinsoku/split/gotest"
)

func units(sh gotest.Shard) []string {
	if sh.Rest {
		return nil
	}
	return slices.Clone(sh.Packages)
}
