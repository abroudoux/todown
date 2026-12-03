package main

import "testing"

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
