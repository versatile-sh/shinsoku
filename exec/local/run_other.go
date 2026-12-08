//go:build !unix

package local

import (
	"context"
	"errors"
	"os"

	"github.com/versatile-sh/shinsoku/schema"
)

var errNoShell = errors.New("local execution needs a Unix system")

func (Executor) run(context.Context, string, []string, string, *os.File, *os.File) (rusage, int, error) {
	return rusage{}, schema.NoExit, errNoShell
}
