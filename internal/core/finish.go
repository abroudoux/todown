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
//
// With one entry in f.Videos, that video is the film. With several it makes
// one .mkv per video instead (see finishEpisodes) and returns their folder.
func (c *Core) Finish(ctx context.Context, f Film) (string, error) {
	if len(f.Videos) > 1 {
		return c.finishEpisodes(ctx, f)
	}
	var video string
	if len(f.Videos) == 1 {
		// The torrent holds several files: the chosen video is the film.
		video = filepath.Join(f.Source, f.Videos[0])
		if st, err := os.Stat(f.Source); err == nil && !st.IsDir() {
			video = f.Source
		}
		if _, err := os.Stat(video); err != nil {
			return "", fmt.Errorf("vidéo introuvable : %s", f.Videos[0])
		}
	} else {
		var err error
		if video, err = media.FindVideo(f.Source); err != nil {
			return "", err
		}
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

// finishEpisodes makes OutDir/(Year) Title/<episode>.mkv for each of
// f.Videos, with subtitles found by file hash only: the title and IMDb id
// are the whole torrent's, not the episode's. A video whose .mkv already
// exists is skipped, so a film stopped by the subtitle quota resumes where
// it stopped. It returns the folder.
func (c *Core) finishEpisodes(ctx context.Context, f Film) (string, error) {
	dir := filepath.Join(f.OutDir, filmName(f.Title, f.Year, 0))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	// media.Remux writes "<out>.part.mkv" and renames it only once ffmpeg
	// succeeded, so an existing .mkv is always complete. A host stopped
	// mid-remux leaves the partial file behind: drop it.
	if left, _ := filepath.Glob(filepath.Join(dir, "*.part.mkv")); len(left) > 0 {
		for _, p := range left {
			os.Remove(p)
		}
	}
	// A torrent of a single file is that file.
	single := false
	if st, err := os.Stat(f.Source); err == nil && !st.IsDir() {
		single = true
	}
	names := episodeNames(f.Videos)
	c.logf("→ post-traitement de %s : %d vidéos", f.name(), len(f.Videos))
	for i, v := range f.Videos {
		if ctx.Err() != nil {
			return "", errors.New("annulé")
		}
		video := filepath.Join(f.Source, v)
		if single {
			video = f.Source
		}
		out := filepath.Join(dir, names[i]+".mkv")
		if _, err := os.Stat(out); err == nil {
			continue // made before a quota wait
		}
		if sameFile(video, out) {
			return "", fmt.Errorf("la vidéo source est déjà %s", out)
		}
		if _, err := os.Stat(video); err != nil {
			return "", fmt.Errorf("vidéo introuvable : %s", v)
		}
		c.logf("  %s", v)

		tmp, err := os.MkdirTemp("", "todown-subs-*")
		if err != nil {
			return "", err
		}
		tracks, err := c.subtitles(ctx, Film{}, video, filepath.Join(tmp, "subs"))
		if ctx.Err() != nil {
			os.RemoveAll(tmp)
			return "", errors.New("annulé")
		}
		if err != nil {
			os.RemoveAll(tmp)
			return "", err // quota: the .mkv made so far stay, the rest waits
		}
		c.progress("création de " + names[i] + ".mkv (sans réencodage)")
		err = media.Remux(video, tracks, out)
		os.RemoveAll(tmp)
		if err != nil {
			return "", err
		}
		if len(tracks) == 0 {
			c.warn("%s : aucun sous-titre intégré", names[i])
		}
	}
	c.logf("✓ %s", dir)
	return dir, nil
}

// episodeNames names the .mkv of each video, "(2)", "(3)"… added when two
// videos would get the same name. The result only depends on videos, so a
// resumed film finds the names it used before.
func episodeNames(videos []string) []string {
	names := make([]string, len(videos))
	used := map[string]bool{}
	for i, v := range videos {
		base := sanitize(episodeName(filepath.Base(v)))
		name := base
		for n := 2; used[strings.ToLower(name)]; n++ {
			name = fmt.Sprintf("%s (%d)", base, n)
		}
		used[strings.ToLower(name)] = true
		names[i] = name
	}
	return names
}

var (
	bracketTagRe = regexp.MustCompile(`\s*\[[^\]]*\]`)
	parenTagRe   = regexp.MustCompile(`(?i)\s*\((?:480p|576p|720p|1080p|2160p|4k|bluray|webrip|web-dl|hdtv|x264|x265|hevc|yts[^)]*)\)`)
	releaseTagRe = regexp.MustCompile(`(?i)^(?:480p|576p|720p|1080p|2160p|4k|bluray|brrip|bdrip|webrip|web-dl|web|hdtv|dvdrip|x264|x265|h264|h265|hevc|10bit|aac|yts|yify)(?:[-.].*)?$`)
)

// episodeName is a video's file name without its extension and release
// tags: "E01.Del.1.1080p.BluRay.x264.mp4" → "E01 Del 1", "Ep 1 [720p].mp4"
// → "Ep 1".
func episodeName(file string) string {
	base := strings.TrimSuffix(file, filepath.Ext(file))
	name := bracketTagRe.ReplaceAllString(base, "")
	name = parenTagRe.ReplaceAllString(name, "")
	name = strings.NewReplacer(".", " ", "_", " ").Replace(name)
	words := strings.Fields(name)
	for i, w := range words {
		if releaseTagRe.MatchString(w) {
			words = words[:i]
			break
		}
	}
	name = strings.TrimRight(strings.Join(words, " "), " -")
	if name == "" {
		return base
	}
	return name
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
	if hash == "" && f.IMDbID == "" && f.Title == "" {
		c.warn("sous-titres ignorés: empreinte du fichier indisponible")
		return nil, nil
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
	if f.IMDbID == "" && f.Title == "" {
		// By hash only: nothing but subtitles made for this exact file.
		exact := subs[:0]
		for _, s := range subs {
			if s.HashMatch {
				exact = append(exact, s)
			}
		}
		subs = exact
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
