package deeplink

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// TorrentProgID is the Windows ProgID under which todown appears in
// « Ouvrir avec » for .torrent files, without becoming their default app.
const TorrentProgID = "todown.torrent"

// FindTorrent returns the absolute path of the first argument that is an
// existing .torrent file (any case; a file:// URL counts, Linux may pass
// one), "" when none: the OS opens the app with it (« Ouvrir avec todown »).
func FindTorrent(args []string) string {
	for _, a := range args {
		if strings.HasPrefix(strings.ToLower(a), "file:") {
			u, err := url.Parse(a)
			if err != nil || (u.Host != "" && u.Host != "localhost") {
				continue
			}
			a = u.Path
		}
		if !strings.EqualFold(filepath.Ext(a), ".torrent") {
			continue
		}
		abs, err := filepath.Abs(a)
		if err != nil {
			continue
		}
		if fi, err := os.Stat(abs); err == nil && fi.Mode().IsRegular() {
			return abs
		}
	}
	return ""
}
