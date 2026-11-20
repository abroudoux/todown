//go:build !windows

package main

import (
	"os/exec"
	"path/filepath"
	"runtime"
)

// revealCommand selects path in the Finder; on Linux it opens the folder
// holding it.
func revealCommand(path string) *exec.Cmd {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", "-R", path)
	}
	return exec.Command("xdg-open", filepath.Dir(path))
}
