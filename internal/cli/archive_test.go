package cli

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/abroudoux/todown/internal/archive"
	"github.com/abroudoux/todown/internal/letterboxd"
	"github.com/abroudoux/todown/internal/yts"
)

func TestArchiveChoice(t *testing.T) {
	sure := archive.Candidate{Item: archive.Item{ID: "film-a"}, Height: 720, Size: 3 << 29, Sure: true}
	maybe := archive.Candidate{Item: archive.Item{ID: "film-b"}, Height: 480, Size: 700 << 20}

	hash, msg, err := archiveChoice([]archive.Candidate{sure, maybe})
	if err != nil || hash != "ia:film-a" || msg != "Internet Archive 720p (1.50 GB)" {
		t.Fatalf("sûr: %q %q %v", hash, msg, err)
	}

	hash, _, err = archiveChoice([]archive.Candidate{maybe, sure})
	if err != nil || hash != "ia:film-a" {
		t.Fatalf("sûr en second: %q %v", hash, err)
	}

	_, _, err = archiveChoice([]archive.Candidate{maybe})
	want := "trouvé sur Internet Archive, à vérifier dans l'app : " + archive.PageURL("film-b")
	if err == nil || err.Error() != want {
		t.Fatalf("proposé: %v", err)
	}

	_, _, err = archiveChoice(nil)
	if !errors.Is(err, yts.ErrNotFound) {
		t.Fatalf("aucun: %v", err)
	}
}

func TestArchiveFindFailureIsFrench(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	old := archive.BaseURL
	archive.BaseURL = srv.URL
	defer func() { archive.BaseURL = old }()

	_, _, err := archiveFind(context.Background(), srv.Client(), letterboxd.Film{Title: "Film", Year: 1950})
	if !errors.Is(err, yts.ErrNotFound) {
		t.Fatalf("errors.Is: %v", err)
	}
	want := yts.ErrNotFound.Error() + " (recherche Internet Archive impossible)"
	if err.Error() != want {
		t.Fatalf("err = %q, want %q", err, want)
	}
}

func TestNeedsArchive(t *testing.T) {
	if !needsArchive(nil, yts.ErrNotFound) {
		t.Error("introuvable sur YTS")
	}
	if !needsArchive(&yts.Movie{}, nil) {
		t.Error("film sans torrent")
	}
	if needsArchive(&yts.Movie{Torrents: []yts.Torrent{{}}}, nil) {
		t.Error("film avec torrent")
	}
	if needsArchive(nil, errors.New("réseau")) {
		t.Error("autre erreur")
	}
}
