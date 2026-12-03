//go:build !windows

package uninstall

import "os"

// removeApp removes the app: the .app bundle on macOS, the binary elsewhere.
// A running program can be removed there.
func removeApp(target string) error { return os.RemoveAll(target) }
