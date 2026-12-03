package update

import (
	"path/filepath"
	"runtime"
	"strings"
)

var goos, goarch = runtime.GOOS, runtime.GOARCH

// Target is what an update replaces: on macOS the .app bundle containing exe
// (…/todown.app/Contents/MacOS/todown), otherwise exe itself.
func Target(exe string) string {
	if goos != "darwin" {
		return exe
	}
	dir := filepath.Dir(exe)
	macos := filepath.Dir(filepath.Dir(dir))
	if filepath.Base(dir) == "MacOS" && filepath.Base(filepath.Dir(dir)) == "Contents" && strings.HasSuffix(macos, ".app") {
		return macos
	}
	return exe
}
