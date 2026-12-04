package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/abroudoux/todown/internal/archive"
	"github.com/abroudoux/todown/internal/yts"
)

func TestArchiveChoice(t *testing.T) {
	sure := archive.Candidate{Item: archive.Item{ID: "film-a"}, Height: 720, Size: 3 << 29, Sure: true}
	maybe := archive.Candidate{Item: archive.Item{ID: "film-b"}, Height: 480, Size: 700 << 20}

	hash, msg, err := archiveChoice([]archive.Candidate{sure, maybe})
	if err != nil || hash != "ia:film-a" || msg != "✓ Internet Archive 720p (1.50 GB)" {
		t.Fatalf("sûr: %q %q %v", hash, msg, err)
	}

	_, _, err = archiveChoice([]archive.Candidate{maybe})
	want := "trouvé sur Internet Archive, à vérifier dans l'app : " + archive.PageURL("film-b")
	if err == nil || err.Error() != want {
		t.Fatalf("proposé: %v", err)
	}
	if strings.HasPrefix(err.Error(), "ia:") {
		t.Fatal("unexpected")
	}

	_, _, err = archiveChoice(nil)
	if !errors.Is(err, yts.ErrNotFound) {
		t.Fatalf("aucun: %v", err)
	}
}
