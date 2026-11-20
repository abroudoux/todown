package core

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/abroudoux/todown/internal/media"
	"github.com/abroudoux/todown/internal/opensubtitles"
)

type language struct {
	code  string // OpenSubtitles code
	iso3  string // MKV track language
	title string
}

// Order matters: French is the default track.
var languages = []language{
	{"fr", "fre", "Français"},
	{"en", "eng", "English"},
}

var titleYearRe = regexp.MustCompile(`^(.*?)\s*[\(\[]?((?:19|20)\d{2})[\)\]]?`)

// TitleFromPath guesses "Title (Year)" from a YTS-style name such as
// "The Matrix (1999) [1080p] [BluRay] [YTS.MX]".
func TitleFromPath(path string) (string, int) {
	base := filepath.Base(path)
	if ext := filepath.Ext(base); len(ext) <= 5 {
		base = strings.TrimSuffix(base, ext)
	}
	base = strings.NewReplacer(".", " ", "_", " ").Replace(base)
	if m := titleYearRe.FindStringSubmatch(base); m != nil && strings.TrimSpace(m[1]) != "" {
		y, _ := strconv.Atoi(m[2])
		return strings.TrimSpace(m[1]), y
	}
	return strings.TrimSpace(base), 0
}

// filmName names a film's file "(1975) Three Days of the Condor - 1h57"
// (+ ".mkv"): the year first, the length last when known.
func filmName(title string, year int, length time.Duration) string {
	name := title
	if year > 0 {
		name = fmt.Sprintf("(%d) %s", year, title)
	}
	if m := int(length.Round(time.Minute).Minutes()); m > 0 {
		if m < 60 {
			name += fmt.Sprintf(" - %dmin", m)
		} else {
			name += fmt.Sprintf(" - %dh%02d", m/60, m%60)
		}
	}
	return sanitize(name)
}

// Finish builds OutDir/(Year) Title - 1h57.mkv with synced FR/EN subtitles
// and returns its path. Missing subtitles are reported as warnings, not
// errors: the MKV is still made. A *opensubtitles.QuotaError stops it
// before the remux: the film is made once the quota resets.
func (c *Core) Finish(ctx context.Context, f Film) (string, error) {
	video, err := media.FindVideo(f.Source)
	if err != nil {
		return "", err
	}

	// The mkv goes straight into the chosen folder, no sub-folder per film.
	if err := os.MkdirAll(f.OutDir, 0o755); err != nil {
		return "", err
	}
	out := filepath.Join(f.OutDir, filmName(f.Title, f.Year, media.Duration(video))+".mkv")
	if sameFile(video, out) {
		return "", fmt.Errorf("la vidéo source est déjà %s", out)
	}

	c.logf("→ post-traitement de %s\n  %s", f.name(), video)

	// Subtitles are prepared in a temporary folder: once embedded in the mkv,
	// the .srt files are of no use.
	tmp, err := os.MkdirTemp("", "todown-subs-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	tracks, err := c.subtitles(ctx, f, video, filepath.Join(tmp, "subs"))
	if ctx.Err() != nil {
		return "", errors.New("annulé")
	}
	if err != nil {
		return "", err // quota: the film is made once it resets
	}

	c.progress("création du .mkv (sans réencodage)")
	if err := media.Remux(video, tracks, out); err != nil {
		return "", err
	}

	c.logf("✓ %s", out)
	if len(tracks) == 0 {
		c.warn("aucun sous-titre intégré")
	}
	for _, t := range tracks {
		c.logf("  sous-titres %s intégrés", t.Title)
	}
	return out, nil
}

// subtitles downloads and syncs every language; it returns the tracks to
// embed. A *opensubtitles.QuotaError stops it: the film waits for the quota
// to reset rather than being made without subtitles.
func (c *Core) subtitles(ctx context.Context, f Film, video, base string) ([]media.Track, error) {
	osc, err := opensubtitles.New(&http.Client{Timeout: 30 * time.Second, Transport: c.HTTP.Transport})
	if err != nil {
		c.warn("sous-titres ignorés: %v", err)
		return nil, nil
	}
	hash, err := opensubtitles.Hash(video)
	if err != nil {
		hash = ""
	}

	var tracks []media.Track
	for _, lang := range languages {
		if ctx.Err() != nil {
			return tracks, nil
		}
		path, err := c.subtitle(ctx, osc, f, lang, video, hash, base)
		var quota *opensubtitles.QuotaError
		if errors.As(err, &quota) {
			return nil, quota
		}
		if err != nil {
			c.warn("sous-titres %s: %v", lang.title, err)
			continue
		}
		tracks = append(tracks, media.Track{Path: path, Language: lang.iso3, Title: lang.title})
	}
	if len(tracks) > 0 {
		tracks[0].Default = true
	}
	return tracks, nil
}

// subtitle fetches the best subtitle for lang, syncs it, and saves it as
// <base>.<lang>.srt. It tries a few candidates in case a download fails.
func (c *Core) subtitle(ctx context.Context, osc *opensubtitles.Client, f Film, lang language, video, hash, base string) (string, error) {
	c.progress("recherche des sous-titres " + lang.title)
	subs, err := osc.Search(opensubtitles.Query{
		IMDbID: f.IMDbID, Title: f.Title, Year: f.Year, MovieHash: hash, Language: lang.code,
	})
	if err != nil {
		return "", err
	}
	if len(subs) == 0 {
		return "", errors.New("aucun résultat sur OpenSubtitles")
	}

	final := fmt.Sprintf("%s.%s.srt", base, lang.code)
	var lastErr error
	for i, s := range subs {
		if i == 5 || ctx.Err() != nil {
			break
		}
		data, err := osc.Download(s)
		if err != nil {
			var quota *opensubtitles.QuotaError
			if errors.As(err, &quota) {
				return "", quota
			}
			lastErr = err
			continue
		}

		raw := fmt.Sprintf("%s.%s.orig.srt", base, lang.code)
		if err := os.WriteFile(raw, data, 0o644); err != nil {
			return "", err
		}

		if s.HashMatch {
			c.progress(fmt.Sprintf("sous-titres %s faits pour ce fichier exact (%s), synchronisation de contrôle", lang.title, s.Release))
		} else {
			c.progress(fmt.Sprintf("synchronisation %s sur l'audio (%s)", lang.title, s.Release))
		}
		res, err := media.Sync(ctx, video, raw, final)
		if err != nil {
			c.warn("synchronisation %s échouée, sous-titres gardés tels quels: %v", lang.title, firstLine(err))
			if err := os.Rename(raw, final); err != nil {
				return "", err
			}
			return final, nil
		}
		if res.Score == 0 {
			c.progress(fmt.Sprintf("sous-titres %s: pas de calage fiable sur l'audio, gardés tels quels", lang.title))
		}
		os.Remove(raw)
		return final, nil
	}
	if lastErr == nil {
		lastErr = errors.New("téléchargement impossible")
	}
	return "", lastErr
}

func (c *Core) progress(msg string) { c.logf("  … %s", msg) }
func (c *Core) warn(format string, args ...any) {
	c.logf("  ! %s", fmt.Sprintf(format, args...))
}

func sameFile(a, b string) bool {
	sa, err1 := os.Stat(a)
	sb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(sa, sb)
}
