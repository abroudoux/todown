package deeplink

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Register declares todown:// so that a click on a todown link starts exe
// with the link as argument: a desktop entry for the scheme, made the
// default handler with xdg-mime (written again only when it changed).
func Register(exe string) error {
	dir := os.Getenv("XDG_DATA_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(home, ".local", "share")
	}
	dir = filepath.Join(dir, "applications")
	path := filepath.Join(dir, desktopFile)
	entry := desktopEntry(exe)
	if cur, err := os.ReadFile(path); err != nil || string(cur) != entry {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(entry), 0o644); err != nil {
			return err
		}
		if p, err := exec.LookPath("update-desktop-database"); err == nil {
			_ = exec.Command(p, dir).Run()
		}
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
