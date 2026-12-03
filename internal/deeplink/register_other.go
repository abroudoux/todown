//go:build !windows && !linux

package deeplink

// Register does nothing on macOS: the app's Info.plist declares todown://.
func Register(string) error { return nil }

// Registered returns "" on macOS: nothing to remove besides the app.
func Registered() string { return "" }

// Unregister does nothing on macOS: the scheme goes away with the app.
func Unregister() error { return nil }
