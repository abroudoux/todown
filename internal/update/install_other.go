//go:build !darwin && !windows && !linux

package update

import (
	"os/exec"
	"strconv"
)

// Install: no release file exists for this system.
func Install(downloaded, exe string) (func() error, error) {
	return nil, ErrNoAsset
}

// relaunchCmd is never used here (Install always fails); it only keeps the
// package and its tests building.
func relaunchCmd(pid int, target string) *exec.Cmd {
	return exec.Command(target, strconv.Itoa(pid))
}
