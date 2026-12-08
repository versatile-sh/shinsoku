// Command shinsoku runs a project's check as parallel steps, records every step and proves parity with a serial run.
package main

import (
	"os"

	"github.com/versatile-sh/shinsoku/app"
)

func main() {
	smallPages()
	os.Exit(app.Main(os.Args[1:], os.Stdout, os.Stderr))
}
