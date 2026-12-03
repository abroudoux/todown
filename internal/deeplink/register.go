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
	}
}

// desktopFile is the name of the desktop entry declaring the scheme on Linux.
const desktopFile = "todown-url.desktop"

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
