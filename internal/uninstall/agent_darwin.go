//go:build darwin

package uninstall

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Labels of the launchd agents todown installs: the relaunch of the host
// and the former daily list sync.
var agentLabels = []string{"com.todown.watcher", "com.todown.lists"}

func plistPath(label string) string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist")
}

// agentPlists returns the plists of the installed agents.
func agentPlists() []string {
	var out []string
	for _, l := range agentLabels {
		if p := plistPath(l); exists(p) {
			out = append(out, p)
		}
	}
	return out
}

// RemoveAgents unloads and removes the launchd agents of todown.
func RemoveAgents() error {
	var errs []error
	for _, l := range agentLabels {
		errs = append(errs, RemoveAgent(l))
	}
	return errors.Join(errs...)
}

// RemoveAgent unloads the launchd agent label and removes its plist. A
// missing agent is fine.
func RemoveAgent(label string) error {
	// bootout fails harmlessly when the agent is not loaded.
	_ = launchctl("bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), label))
	if err := os.Remove(plistPath(label)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
