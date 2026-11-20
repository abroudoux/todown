//go:build windows

package client

import (
	"os/exec"
	"syscall"
)

// detachedProcess (DETACHED_PROCESS): no console, so closing the one that
// started todown does not stop the host.
const detachedProcess = 0x00000008

// detach lets cmd outlive the console that started it.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | detachedProcess,
		HideWindow:    true,
	}
}
