// Command jove is the single jove binary: server, runner and CLI.
package main

import (
	"os"

	"jove.run/jove/internal/cli"
)

func main() {
	os.Exit(cli.Main())
}
