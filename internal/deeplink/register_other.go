//go:build !windows && !linux

package deeplink

// Register does nothing on macOS: the app's Info.plist declares todown://.
func Register(string) error { return nil }
