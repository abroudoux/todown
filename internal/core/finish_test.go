package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Ported from torrent-downloader/cmd/todown/finish_test.go.

func TestFilmName(t *testing.T) {
	for _, c := range []struct {
		title  string
		year   int
		length time.Duration
		want   string
	}{
		{"Three Days of the Condor", 1975, 117*time.Minute + 20*time.Second, "(1975) Three Days of the Condor - 1h57"},
		{"La Grande Extase", 1974, 45 * time.Minute, "(1974) La Grande Extase - 45min"},
		{"Faces", 1968, 2*time.Hour + 5*time.Minute, "(1968) Faces - 2h05"},
		{"Sans durée", 2001, 0, "(2001) Sans durée"},
		{"AC/DC: Live", 0, 0, "AC-DC- Live"},
	} {
		if got := filmName(c.title, c.year, c.length); got != c.want {
			t.Errorf("filmName(%q) = %q, want %q", c.title, got, c.want)
		}
	}
}

func TestFilmInFindsBothLayouts(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"Faces (1968)/Faces (1968).mkv", "(1975) Three Days of the Condor - 1h57/Three Days of the Condor (1975).mkv", "(1970) Husbands - 2h22.mkv", "(1970) Husbands of Paris.mkv"} {
		p := filepath.Join(dir, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, nil, 0o644)
	}
	if !filmIn(dir, "Faces (1968)") || !filmIn(dir, "Three Days of the Condor (1975)") || !filmIn(dir, "Husbands (1970)") ||
		filmIn(dir, "Tootsie (1982)") || filmIn(dir, "Husbands of (1970)") {
		t.Fatal("filmIn ne reconnaît pas les deux façons de nommer les dossiers")
	}
}

func TestTitleFromPath(t *testing.T) {
	for in, want := range map[string]struct {
		title string
		year  int
	}{
		"/dl/The Matrix (1999) [1080p] [BluRay] [YTS.MX]": {"The Matrix", 1999},
		"/dl/Faces.1968.1080p.mp4":                        {"Faces", 1968},
		"/dl/Sans annee.mkv":                              {"Sans annee", 0},
	} {
		title, year := TitleFromPath(in)
		if title != want.title || year != want.year {
			t.Errorf("TitleFromPath(%q) = %q, %d", in, title, year)
		}
	}
}
