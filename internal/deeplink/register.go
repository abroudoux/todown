package deeplink

import (
	"fmt"
	"strings"
)

// regValue is one value of the registry keys declaring the scheme on
// Windows, under HKEY_CURRENT_USER (no administrator rights needed).
type regValue struct{ Key, Name, Value string }

func windowsEntries(exe string) []regValue {
	const root = `Software\Classes\` + Scheme
	return []regValue{
		{root, "", "URL:todown"},
		{root, "URL Protocol", ""},
		{root + `\DefaultIcon`, "", fmt.Sprintf(`"%s",0`, exe)},
		{root + `\shell\open\command`, "", fmt.Sprintf(`"%s" "%%1"`, exe)},
		// « Ouvrir avec todown » for .torrent files: listed among the apps
		// that can open them, the default app (.torrent's own value) kept.
		{torrentOpenWithKey, TorrentProgID, ""},
		{torrentClassKey, "", "Fichier torrent"},
		{torrentClassKey + `\DefaultIcon`, "", fmt.Sprintf(`"%s",0`, exe)},
		{torrentClassKey + `\shell\open\command`, "", fmt.Sprintf(`"%s" "%%1"`, exe)},
	}
}

// Registry keys of « Ouvrir avec todown » for .torrent files.
const (
	torrentOpenWithKey = `Software\Classes\.torrent\OpenWithProgids`
	torrentClassKey    = `Software\Classes\` + TorrentProgID
)

// desktopFile is the name of the desktop entry declaring the scheme on Linux.
const desktopFile = "todown-url.desktop"

// torrentDesktopFile is the name of the visible desktop entry listing todown
// in « Ouvrir avec » for .torrent files on Linux (not made their default): a
// NoDisplay entry is left out of that list.
const torrentDesktopFile = "todown.desktop"

func torrentDesktopEntry(exe string) string {
	return "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=todown\n" +
		"Comment=Télécharge un film à partir d'un fichier .torrent, avec sous-titres\n" +
		"Exec=" + quoteExec(exe) + " %f\n" +
		"MimeType=application/x-bittorrent;\n" +
		"Categories=Network;FileTransfer;\n" +
		"Terminal=false\n"
}

func desktopEntry(exe string) string {
	return "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=todown\n" +
		"Exec=" + quoteExec(exe) + " %u\n" +
		"MimeType=x-scheme-handler/" + Scheme + ";\n" +
		"NoDisplay=true\n" +
		"Terminal=false\n"
}

// quoteExec quotes a path for the Exec key of a desktop entry.
func quoteExec(p string) string {
	r := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", "$", `\\$`)
	return `"` + r.Replace(p) + `"`
}
