//go:build !windows

package client

import (
	"os/exec"
	"syscall"
)

// detach lets cmd outlive the terminal that started it.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
