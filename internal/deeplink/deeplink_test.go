package deeplink

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	ok := map[string]string{
		Link("https://letterboxd.com/film/faces/"):                              "https://letterboxd.com/film/faces/",
		"todown://add?url=https%3A%2F%2Fletterboxd.com%2Fdave%2Flist%2Fbest%2F": "https://letterboxd.com/dave/list/best/",
		"TODOWN://add/?url=https://letterboxd.com/dave/watchlist/":              "https://letterboxd.com/dave/watchlist/",
		"todown:add?url=https://boxd.it/abcd":                                   "https://boxd.it/abcd",
	}
	for raw, want := range ok {
		if got, err := Parse(raw); err != nil || got != want {
			t.Errorf("Parse(%q) = %q, %v ; attendu %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{
		"https://letterboxd.com/film/faces/",
		"todown://delete?url=https://letterboxd.com/film/faces/",
		"todown://add?url=https://example.com/film/faces/",
		"todown://add?url=file:///etc/passwd",
		"todown://add",
	} {
		if got, err := Parse(raw); err == nil {
			t.Errorf("Parse(%q) = %q, erreur attendue", raw, got)
		}
	}
}

func TestFind(t *testing.T) {
	if got := Find([]string{"-psn_0_1", "todown://add?url=x"}); got != "todown://add?url=x" {
		t.Fatalf("%q", got)
	}
	if Find([]string{"status"}) != "" {
		t.Fatal("pas de lien attendu")
	}
}

func TestWindowsEntries(t *testing.T) {
	e := windowsEntries(`C:\Users\Moi\Téléchargements\todown.exe`)
	cmd := e[len(e)-1]
	if cmd.Key != `Software\Classes\todown\shell\open\command` || cmd.Value != `"C:\Users\Moi\Téléchargements\todown.exe" "%1"` {
		t.Fatalf("%+v", cmd)
	}
	if e[1].Name != "URL Protocol" {
		t.Fatalf("%+v", e[1])
	}
}

func TestDesktopEntry(t *testing.T) {
	d := desktopEntry(`/home/moi/Mes Apps/todown`)
	for _, want := range []string{`Exec="/home/moi/Mes Apps/todown" %u`, "MimeType=x-scheme-handler/todown;", "NoDisplay=true"} {
		if !strings.Contains(d, want) {
			t.Errorf("%q absent de\n%s", want, d)
		}
	}
	if q := quoteExec(`/a"b$c`); q != `"/a\\"b\\$c"` {
		t.Fatalf("%s", q)
	}
}
