//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// revealCommand selects path in the Explorer. The command line is written
// by hand: Go would quote "/select,<path>" as one argument when the path
// has spaces (every film name), which the Explorer does not understand.
func revealCommand(path string) *exec.Cmd {
	cmd := exec.Command("explorer")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer /select,"` + path + `"`}
	return cmd
}
