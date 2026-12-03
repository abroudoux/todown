package deeplink

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindTorrent(t *testing.T) {
	d := t.TempDir()
	torrent := filepath.Join(d, "Film.TORRENT")
	txt := filepath.Join(d, "Film.txt")
	for _, p := range []string{torrent, txt} {
		if err := os.WriteFile(p, []byte("d4:infoe"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := FindTorrent([]string{"-psn_0_1", txt, filepath.Join(d, "Absent.torrent"), torrent}); got != torrent {
		t.Fatalf("FindTorrent = %q, attendu %q", got, torrent)
	}
	if got := FindTorrent([]string{txt, filepath.Join(d, "Absent.torrent"), "status"}); got != "" {
		t.Fatalf("FindTorrent = %q, attendu rien", got)
	}
	if got := FindTorrent([]string{d}); got != "" { // a folder is not a file
		t.Fatalf("FindTorrent(dossier) = %q", got)
	}
	// Linux may pass a file:// URL for %u.
	u := (&url.URL{Scheme: "file", Path: torrent}).String()
	if got := FindTorrent([]string{u}); got != torrent {
		t.Fatalf("FindTorrent(%q) = %q", u, got)
	}
	// A relative path comes back absolute.
	t.Chdir(d)
	if got := FindTorrent([]string{"Film.TORRENT"}); !filepath.IsAbs(got) || !strings.HasSuffix(got, "Film.TORRENT") {
		t.Fatalf("FindTorrent(relatif) = %q", got)
	}
}

func TestWindowsEntriesDeclareTorrent(t *testing.T) {
	exe := `C:\Users\Moi\todown.exe`
	var openWith, command bool
	for _, e := range windowsEntries(exe) {
		if strings.EqualFold(e.Key, `Software\Classes\.torrent`) {
			t.Fatalf("la valeur par défaut de .torrent ne doit pas changer : %+v", e)
		}
		if e.Key == `Software\Classes\.torrent\OpenWithProgids` && e.Name == TorrentProgID && e.Value == "" {
			openWith = true
		}
		if e.Key == `Software\Classes\`+TorrentProgID+`\shell\open\command` && e.Name == "" && e.Value == `"C:\Users\Moi\todown.exe" "%1"` {
			command = true
		}
	}
	if TorrentProgID != "todown.torrent" || !openWith || !command {
		t.Fatalf("ProgID %q, OpenWithProgids %v, commande %v", TorrentProgID, openWith, command)
	}
}

func TestDesktopEntryDeclaresTorrent(t *testing.T) {
	d := torrentDesktopEntry("/opt/todown/todown")
	for _, want := range []string{
		"Type=Application\n", "Name=todown\n", "Comment=", `Exec="/opt/todown/todown" %f` + "\n",
		"MimeType=application/x-bittorrent;\n", "Categories=Network;FileTransfer;\n", "Terminal=false\n",
	} {
		if !strings.Contains(d, want) {
			t.Errorf("%q absent de\n%s", want, d)
		}
	}
	if strings.Contains(d, "NoDisplay") {
		t.Fatalf("l'entrée .torrent doit être visible dans « Ouvrir avec »\n%s", d)
	}
	if u := desktopEntry("/opt/todown/todown"); strings.Contains(u, "bittorrent") {
		t.Fatalf("l'entrée des liens ne déclare pas les .torrent\n%s", u)
	}
}
