// todown is the command line of todown (see internal/cli). The desktop app
// carries the same command line in its own binary.
package main

import (
	"os"

	"github.com/abroudoux/todown/internal/cli"
)

func main() { os.Exit(cli.Run(os.Args[1:])) }
