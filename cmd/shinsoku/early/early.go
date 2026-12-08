// Package early answers a run from the daemon while its variable is initialised, before the packages that start slowly initialise.
// Go initialises packages in import-path order once their imports are ready, so this one runs ahead of the YAML parser.
package early

import (
	"os"
	"time"

	"github.com/versatile-sh/shinsoku/daemon"
	"github.com/versatile-sh/shinsoku/version"
)

// Session is the run's daemon session, nil when none answered; a replayed run exits while Session is initialised.
var Session = open()

func open() *daemon.Session {
	s := daemon.Open(os.Args[1:], os.Environ(), version.Number, time.Now)
	if code, ok := s.Replay(os.Stdout); ok {
		os.Exit(code)
	}
	return s
}
