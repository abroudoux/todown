// Package version is todown's build version, set at build time:
//
//	go build -ldflags "-X github.com/abroudoux/todown/internal/version.Version=1.2.0"
//
// The desktop app and the todown it ships are built with the same value,
// so the app can tell a host of another version (see client.RequireVersion).
package version

// Version is "dev" for a build without the flag.
var Version = "dev"

// IsDev reports whether v is a development build (no version set).
func IsDev(v string) bool { return v == "" || v == "dev" }
