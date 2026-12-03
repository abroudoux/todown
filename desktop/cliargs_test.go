package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCLIArgs(t *testing.T) {
	cases := map[string]struct{ in, want []string }{
		"app":      {nil, nil},
		"finder":   {[]string{"-psn_0_12345"}, nil},
		"xcode":    {[]string{"-NSDocumentRevisionsDebugMode", "YES"}, nil},
		"hôte":     {[]string{"__serve"}, []string{"__serve"}},
		"commande": {[]string{"status"}, []string{"status"}},
	}
	for name, c := range cases {
		if got := cliArgs(c.in); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, attendu %q", name, got, c.want)
		}
	}
}

func TestCliArgsIgnoresTorrentPath(t *testing.T) {
	torrent := filepath.Join(t.TempDir(), "Film.torrent")
	if err := os.WriteFile(torrent, []byte("d4:infoe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := cliArgs([]string{"-psn_0_1", torrent}); len(got) != 0 {
		t.Fatalf("cliArgs = %q, un .torrent ouvert avec l'app n'est pas une commande", got)
	}
}

func TestFindLinkTorrentFromSecondInstance(t *testing.T) {
	dir := t.TempDir()
	torrent := filepath.Join(dir, "Film.torrent")
	if err := os.WriteFile(torrent, []byte("d4:infoe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findLink([]string{"Film.torrent"}, dir); got != torrent {
		t.Fatalf("findLink = %q, attendu %q", got, torrent)
	}
	if got := findLink([]string{torrent, "todown://add?url=x"}, ""); got != "todown://add?url=x" {
		t.Fatalf("findLink = %q, le lien todown d'abord", got)
	}
	if got := findLink([]string{"status"}, dir); got != "" {
		t.Fatalf("findLink = %q", got)
	}
}
