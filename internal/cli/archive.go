package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/abroudoux/todown/internal/archive"
	"github.com/abroudoux/todown/internal/core"
	"github.com/abroudoux/todown/internal/letterboxd"
	"github.com/abroudoux/todown/internal/yts"
)

// archiveBudget bounds the Internet Archive search.
const archiveBudget = 15 * time.Second

// archiveFind looks film up on Internet Archive and picks what to download:
// the item hash ("ia:<id>") and the text to print after the ✓ mark.
func archiveFind(ctx context.Context, hc *http.Client, film letterboxd.Film) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, archiveBudget)
	defer cancel()
	cands, err := archive.Find(ctx, hc, archive.Want{
		Title: film.Title, OriginalTitle: film.OriginalTitle, Year: film.Year, Runtime: film.Runtime,
	})
	if err != nil {
		return "", "", fmt.Errorf("%w (recherche Internet Archive impossible)", yts.ErrNotFound)
	}
	return archiveChoice(cands)
}

// archiveChoice takes the first candidate when it is sure. A film only
// proposed is left to the user (the app shows it); no candidate means the
// film is nowhere.
func archiveChoice(cands []archive.Candidate) (hash string, msg string, err error) {
	if len(cands) == 0 {
		return "", "", yts.ErrNotFound
	}
	c := cands[0]
	if !c.Sure {
		return "", "", errors.New("trouvé sur Internet Archive, à vérifier dans l'app : " + archive.PageURL(c.Item.ID))
	}
	return core.ArchivePrefix + c.Item.ID,
		fmt.Sprintf("Internet Archive %dp (%s)", c.Height, humanSize(c.Size)), nil
}

// humanSize writes n bytes like YTS sizes: "1.40 GB", "850.00 MB".
func humanSize(n int64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	}
	return fmt.Sprintf("%.2f MB", float64(n)/(1<<20))
}
