//go:build !darwin

package main

import (
	"fmt"
	"os"
)

// The automatic relaunch of the watcher uses launchd, on macOS only.

func agentSupported() bool { return false }
func agentInstalled() bool { return false }
func kickAgent() bool      { return false }

func installCmd() int {
	fmt.Fprintln(os.Stderr, "todown install n'existe que sur macOS")
	return 2
}

func uninstallCmd() int { return installCmd() }
