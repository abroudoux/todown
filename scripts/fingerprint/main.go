// fingerprint prints the fingerprint of the sources (devbuild.Fingerprint)
// of the current folder, embedded by scripts/build.sh.
package main

import (
	"fmt"
	"os"

	"github.com/abroudoux/todown/internal/devbuild"
)

func main() {
	fp, err := devbuild.Fingerprint(".")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(fp)
}
