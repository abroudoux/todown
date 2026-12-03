package deeplink

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Register declares todown:// so that a click on a todown link starts exe
// with the link as argument: a hidden desktop entry for the scheme, made
// the default handler with xdg-mime, and a visible one listing todown in
// « Ouvrir avec » for .torrent files (not made their default). Each is
// written again only when it changed.
func Register(exe string) error {
	dir, err := applicationsDir()
	if err != nil {
		return err
	}
	changed := false
	for name, entry := range map[string]string{
		desktopFile:        desktopEntry(exe),
		torrentDesktopFile: torrentDesktopEntry(exe),
	} {
		path := filepath.Join(dir, name)
		if cur, err := os.ReadFile(path); err == nil && string(cur) == entry {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(entry), 0o644); err != nil {
			return err
		}
		changed = true
	}
	if changed {
		updateDesktopDatabase(dir)
	}
	xdg, err := exec.LookPath("xdg-mime")
	if err != nil {
		return nil // no xdg-utils: the desktop entry alone may do
	}
	mime := "x-scheme-handler/" + Scheme
	if out, err := exec.Command(xdg, "query", "default", mime).Output(); err == nil && strings.TrimSpace(string(out)) == desktopFile {
		return nil
	}
	return exec.Command(xdg, "default", desktopFile, mime).Run()
}

// updateDesktopDatabase refreshes the MIME cache of dir, when the tool is there.
func updateDesktopDatabase(dir string) {
	if p, err := exec.LookPath("update-desktop-database"); err == nil {
		_ = exec.Command(p, dir).Run()
	}
}

// applicationsDir is the folder of the user's desktop entries.
func applicationsDir() (string, error) {
	dir := os.Getenv("XDG_DATA_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dir, "applications"), nil
}

// Registered returns a desktop entry declaring todown:// or « Ouvrir avec
// todown » for .torrent files, or "" if none is left.
func Registered() string {
	dir, err := applicationsDir()
	if err != nil {
		return ""
	}
	for _, name := range []string{desktopFile, torrentDesktopFile} {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

// Unregister removes the desktop entries declaring todown:// and .torrent
// files.
func Unregister() error {
	dir, err := applicationsDir()
	if err != nil {
		return err
	}
	removed := false
	for _, name := range []string{desktopFile, torrentDesktopFile} {
		err := os.Remove(filepath.Join(dir, name))
		if err == nil {
			removed = true
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	if removed {
		updateDesktopDatabase(dir)
	}
	return nil
}
