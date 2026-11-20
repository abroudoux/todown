// Package paths gives the per-OS folders of todown and a few portable disk
// helpers.
package paths

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

const app = "todown"

func home() string {
	h, _ := os.UserHomeDir()
	return h
}

// ConfigDir is where todown keeps its settings.
func ConfigDir() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = filepath.Join(home(), ".config")
	}
	return filepath.Join(base, app)
}

// xdg returns $name if set, else ~/fallback.
func xdg(name string, fallback ...string) string {
	if d := os.Getenv(name); d != "" {
		return d
	}
	return filepath.Join(append([]string{home()}, fallback...)...)
}

// DataDir is where todown keeps its tools and downloads.
func DataDir() string {
	if runtime.GOOS == "linux" {
		return filepath.Join(xdg("XDG_DATA_HOME", ".local", "share"), app)
	}
	return ConfigDir()
}

// StateDir is where todown keeps its jobs, locks and log.
// TODOWN_STATE_DIR takes precedence.
func StateDir() string {
	if d := os.Getenv("TODOWN_STATE_DIR"); d != "" {
		return d
	}
	if runtime.GOOS == "linux" {
		return filepath.Join(xdg("XDG_STATE_HOME", ".local", "state"), app)
	}
	return filepath.Join(ConfigDir(), "state")
}

// VideosDir is the user's videos folder: ~/Movies on macOS, %USERPROFILE%\Videos
// on Windows, $XDG_VIDEOS_DIR or ~/Videos elsewhere.
func VideosDir() string {
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home(), "Movies")
	case "windows":
		return filepath.Join(home(), "Videos")
	}
	return xdg("XDG_VIDEOS_DIR", "Videos")
}

// ToolsDir holds the helper binaries todown downloads.
func ToolsDir() string { return filepath.Join(DataDir(), "tools") }

// DownloadsDir is the default folder of the raw downloads.
// TODOWN_DOWNLOAD_DIR overrides it.
func DownloadsDir() string {
	if d := os.Getenv("TODOWN_DOWNLOAD_DIR"); d != "" {
		return d
	}
	return filepath.Join(DataDir(), "downloads")
}

// LegacyStateDir is the state folder of older versions (~/.local/state/todown).
func LegacyStateDir() string { return filepath.Join(home(), ".local", "state", app) }

// MigrateLegacy moves the old state folder (LegacyStateDir) to StateDir()
// when the old one exists and the new one does not.
func MigrateLegacy() error {
	legacy := LegacyStateDir()
	state := StateDir()
	if filepath.Clean(legacy) == filepath.Clean(state) {
		return nil
	}
	if _, err := os.Stat(legacy); err != nil {
		return nil
	}
	if _, err := os.Stat(state); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(state), 0o755); err != nil {
		return err
	}
	if err := os.Rename(legacy, state); err == nil {
		return nil
	}
	// Across disks: copy, then remove the old folder.
	if err := copyTree(legacy, state); err != nil {
		os.RemoveAll(state)
		return err
	}
	return os.RemoveAll(legacy)
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	})
}

// existing returns path or its nearest existing parent, and false if none.
func existing(path string) (string, bool) {
	for p := path; ; p = filepath.Dir(p) {
		if _, err := os.Stat(p); err == nil {
			return p, true
		}
		if p == filepath.Dir(p) {
			return "", false
		}
	}
}
