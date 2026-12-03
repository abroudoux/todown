package deeplink

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnregisterLinux(t *testing.T) {
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("XDG_DATA_HOME", filepath.Join(d, "share"))
	t.Setenv("PATH", "") // no xdg-mime nor update-desktop-database
	if err := Register("/opt/todown/todown"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(d, "share", "applications", desktopFile)
	if Registered() != path {
		t.Fatalf("Registered = %q, attendu %q", Registered(), path)
	}
	if err := Unregister(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("%s existe encore : %v", path, err)
	}
	if Registered() != "" {
		t.Fatal("Registered après Unregister")
	}
}

func TestTorrentEntryLinux(t *testing.T) {
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("XDG_DATA_HOME", filepath.Join(d, "share"))
	t.Setenv("PATH", "")
	if err := Register("/opt/todown/todown"); err != nil {
		t.Fatal(err)
	}
	apps := filepath.Join(d, "share", "applications")
	torrent := filepath.Join(apps, torrentDesktopFile)
	if b, err := os.ReadFile(torrent); err != nil || string(b) != torrentDesktopEntry("/opt/todown/todown") {
		t.Fatalf("%s : %q, %v", torrent, b, err)
	}
	// Only the .torrent entry left: still reported, then removed.
	if err := os.Remove(filepath.Join(apps, desktopFile)); err != nil {
		t.Fatal(err)
	}
	if Registered() != torrent {
		t.Fatalf("Registered = %q, attendu %q", Registered(), torrent)
	}
	if err := Unregister(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(torrent); !os.IsNotExist(err) {
		t.Fatalf("%s existe encore : %v", torrent, err)
	}
	if Registered() != "" {
		t.Fatal("Registered après Unregister")
	}
}
