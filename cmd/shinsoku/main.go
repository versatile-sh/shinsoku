// Command shinsoku runs a project's check as parallel steps, records every step and proves parity with a serial run.
package main

import (
	"os"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/cmd/shinsoku/early"
)

var stopProfiles = func() {}

func main() {
	code := app.MainWith(os.Args[1:], os.Stdout, os.Stderr, early.Session)
	stopProfiles()
	os.Exit(code)
}
