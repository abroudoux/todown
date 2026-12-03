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

// desktopFile is the name of the desktop entry declaring the scheme on Linux
// (and .torrent files, for « Ouvrir avec » only: not made their default).
const desktopFile = "todown-url.desktop"

func desktopEntry(exe string) string {
	return "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=todown\n" +
		"Exec=" + quoteExec(exe) + " %u\n" +
		"MimeType=x-scheme-handler/" + Scheme + ";application/x-bittorrent;\n" +
		"NoDisplay=true\n" +
		"Terminal=false\n"
}

// quoteExec quotes a path for the Exec key of a desktop entry.
func quoteExec(p string) string {
	r := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", "$", `\\$`)
	return `"` + r.Replace(p) + `"`
}
