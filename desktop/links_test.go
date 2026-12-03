package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinkInbox(t *testing.T) {
	notified := 0
	b := &linkInbox{notify: func() { notified++ }}
	b.put("todown://add?url=https://example.com/x") // not Letterboxd: ignored
	if b.take() != "" || notified != 0 {
		t.Fatal("lien non Letterboxd accepté")
	}
	b.put("todown://add?url=https%3A%2F%2Fletterboxd.com%2Ffilm%2Ffaces%2F")
	b.put("todown://add?url=https%3A%2F%2Fletterboxd.com%2Ffilm%2Ffaces%2F") // same click, twice
	if notified != 1 {
		t.Fatalf("%d notifications, attendu 1", notified)
	}
	if got := b.take(); got != "https://letterboxd.com/film/faces/" {
		t.Fatalf("take = %q", got)
	}
	if b.take() != "" {
		t.Fatal("le lien doit être pris une seule fois")
	}
}

func TestInboxTakesTorrentPath(t *testing.T) {
	torrent := filepath.Join(t.TempDir(), "Film.torrent")
	if err := os.WriteFile(torrent, []byte("d4:infoe"), 0o644); err != nil {
		t.Fatal(err)
	}
	notified := 0
	b := &linkInbox{notify: func() { notified++ }}
	b.put(filepath.Join(filepath.Dir(torrent), "Absent.torrent")) // missing: ignored
	b.put(torrent)
	b.put(torrent) // macOS event and argument for one opening
	if notified != 1 {
		t.Fatalf("%d notifications, attendu 1", notified)
	}
	if got := b.take(); got != torrent {
		t.Fatalf("take = %q, attendu %q", got, torrent)
	}
}
