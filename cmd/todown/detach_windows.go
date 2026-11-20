//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// detach lets cmd outlive the console that started it.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}
