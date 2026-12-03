//go:build !darwin

package uninstall

// Agents exist on macOS only.

func agentPlists() []string { return nil }

// RemoveAgents does nothing outside macOS.
func RemoveAgents() error { return nil }
