package core

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/media"
	"github.com/abroudoux/todown/internal/opensubtitles"
	"github.com/abroudoux/todown/internal/yts"
)

// ErrNoNewSubtitles: AddSubtitles found nothing to add, the mkv is as it was.
var ErrNoNewSubtitles = errors.New("aucun sous-titre ajouté, fichier inchangé")

// AddSubtitles adds the missing FR/EN subtitles to a finished film's mkv
// (made without them: quota, refusal…). Tracks already there are kept; the
// mkv is replaced only once the new one is complete, and never touched when
// nothing is added (ErrNoNewSubtitles). A *opensubtitles.QuotaError stops it.
func (c *Core) AddSubtitles(ctx context.Context, path string) error {
	f, ok := c.filmOf(path)
	if !ok {
		return errors.New("nom de fichier non reconnu, attendu « (Année) Titre - 1h57.mkv »")
	}
	c.logf("→ sous-titres de %s", f.name())
	osc, err := opensubtitles.New(&http.Client{Timeout: 30 * time.Second, Transport: c.HTTP.Transport})
	if err != nil {
		return err
	}
	have, err := media.SubtitleLanguages(path)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "todown-subs-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	base := filepath.Join(tmp, "subs")

	var tracks []media.Track
	added := 0
	for _, lang := range languages {
		if ctx.Err() != nil {
			return errors.New("annulé")
		}
		if n := slices.Index(have, lang.iso3); n >= 0 {
			srt := fmt.Sprintf("%s.%s.srt", base, lang.code)
			if err := media.ExtractSubtitle(path, n, srt); err != nil {
				return err
			}
			c.progress("sous-titres " + lang.title + " déjà présents, gardés")
			tracks = append(tracks, media.Track{Path: srt, Language: lang.iso3, Title: lang.title})
			continue
		}
		srt, err := c.subtitle(ctx, osc, f, lang, path, "", base)
		var quota *opensubtitles.QuotaError
		if errors.As(err, &quota) {
			return quota
		}
		if err != nil {
			c.warn("sous-titres %s: %v", lang.title, err)
			continue
		}
		tracks = append(tracks, media.Track{Path: srt, Language: lang.iso3, Title: lang.title})
		added++
	}
	if added == 0 {
		return ErrNoNewSubtitles
	}
	tracks[0].Default = true
	c.progress("mise à jour du .mkv (sans réencodage)")
	if err := media.Remux(path, tracks, path); err != nil {
		return err
	}
	c.logf("✓ %s", path)
	return nil
}

var mkvNameRe = regexp.MustCompile(`^\((\d{4})\) (.+?)(?: - (?:\d+h\d{2}|\d+min))?\.mkv$`)

// filmOf finds which film path is: from todown's list when it is still
// there, else from its name "(1977) Bobby Deerfield - 2h04.mkv", with the
// IMDb id from YTS when it knows the title.
func (c *Core) filmOf(path string) (Film, bool) {
	if list, err := jobs.List(); err == nil {
		if i := slices.IndexFunc(list, func(j jobs.Job) bool { return j.Output == path }); i >= 0 {
			return Film{Title: list[i].Title, Year: list[i].Year, IMDbID: list[i].IMDbID}, true
		}
	}
	m := mkvNameRe.FindStringSubmatch(filepath.Base(path))
	if m == nil {
		return Film{}, false
	}
	year, _ := strconv.Atoi(m[1])
	f := Film{Title: m[2], Year: year}
	if mv, err := yts.New(c.HTTP).Find(f.Title, f.Year, ""); err == nil {
		f.IMDbID = mv.IMDbCode
	}
	return f, true
}
