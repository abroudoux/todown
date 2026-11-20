package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/abroudoux/todown/internal/media"
	"github.com/abroudoux/todown/internal/opensubtitles"
)

// job describes a downloaded film to post-process.
type job struct {
	Title  string
	Year   int
	IMDbID string
	Source string // downloaded file or folder
	OutDir string
	Seed   bool
}

func (j job) name() string {
	if j.Year > 0 {
		return fmt.Sprintf("%s (%d)", j.Title, j.Year)
	}
	return j.Title
}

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

func finishCmd(args []string) int {
	fs := flag.NewFlagSet("todown finish", flag.ExitOnError)
	imdb := fs.String("imdb", "", "identifiant IMDb du film (ex: tt0133093), sinon déduit du nom du dossier")
	outDir := fs.String("o", defaultOutDir(), "dossier où créer le film final")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: todown finish [-imdb tt0133093] [-o dossier] <fichier-ou-dossier-du-film>\n\n")
		fs.PrintDefaults()
	}
	fs.Parse(args)
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}

	src, err := filepath.Abs(fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
		return 1
	}
	title, year := titleFromPath(src)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	err = finish(ctx, job{Title: title, Year: year, IMDbID: *imdb, Source: src, OutDir: *outDir})
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
		return 1
	}
	return 0
}

var titleYearRe = regexp.MustCompile(`^(.*?)\s*[\(\[]?((?:19|20)\d{2})[\)\]]?`)

// titleFromPath guesses "Title (Year)" from a YTS-style name such as
// "The Matrix (1999) [1080p] [BluRay] [YTS.MX]".
func titleFromPath(path string) (string, int) {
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

// finish builds OutDir/<name>/<name>.mkv with synced FR/EN subtitles.
// Missing subtitles are reported as warnings, not errors: the MKV is still made.
func finish(ctx context.Context, j job) error {
	video, err := media.FindVideo(j.Source)
	if err != nil {
		return err
	}

	destDir := filepath.Join(j.OutDir, sanitize(j.name()))
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	base := filepath.Join(destDir, sanitize(j.name()))
	out := base + ".mkv"
	if sameFile(video, out) {
		return fmt.Errorf("la vidéo source est déjà %s", out)
	}

	fmt.Printf("→ post-traitement de %s\n  %s\n", j.name(), dimStyle.Render(video))

	// Subtitles are prepared in a temporary folder: once embedded in the mkv,
	// the .srt files are of no use.
	tmp, err := os.MkdirTemp("", "todown-subs-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	tracks := subtitles(ctx, j, video, filepath.Join(tmp, "subs"))
	if ctx.Err() != nil {
		return fmt.Errorf("annulé")
	}

	step("création du .mkv (sans réencodage)")
	if err := media.Remux(video, tracks, out); err != nil {
		return err
	}

	fmt.Printf("%s %s\n", okStyle.Render("✓"), out)
	if len(tracks) == 0 {
		fmt.Printf("  %s\n", warnStyle.Render("aucun sous-titre intégré"))
	}
	for _, t := range tracks {
		fmt.Printf("  sous-titres %s intégrés\n", t.Title)
	}
	return nil
}

// subtitles downloads and syncs every language; it returns the tracks to embed.
func subtitles(ctx context.Context, j job, video, base string) []media.Track {
	osc, err := opensubtitles.FromEnv(&http.Client{Timeout: 30 * time.Second})
	if err != nil {
		warn("sous-titres ignorés: %v (crée une clé sur https://www.opensubtitles.com/consumers)", err)
		return nil
	}
	if _, err := media.SyncTool(); err != nil {
		warn("synchronisation impossible: %v (les sous-titres seront intégrés tels quels)", err)
	}

	hash, err := opensubtitles.Hash(video)
	if err != nil {
		hash = ""
	}

	var tracks []media.Track
	for _, lang := range languages {
		if ctx.Err() != nil {
			return tracks
		}
		path, err := subtitle(ctx, osc, j, lang, video, hash, base)
		if err != nil {
			warn("sous-titres %s: %v", lang.title, err)
			continue
		}
		tracks = append(tracks, media.Track{Path: path, Language: lang.iso3, Title: lang.title})
	}
	if len(tracks) > 0 {
		tracks[0].Default = true
	}
	return tracks
}

// subtitle fetches the best subtitle for lang, syncs it, and saves it as
// <base>.<lang>.srt. It tries a few candidates in case a download fails.
func subtitle(ctx context.Context, osc *opensubtitles.Client, j job, lang language, video, hash, base string) (string, error) {
	step("recherche des sous-titres " + lang.title)
	subs, err := osc.Search(opensubtitles.Query{
		IMDbID: j.IMDbID, Title: j.Title, Year: j.Year, MovieHash: hash, Language: lang.code,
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
			lastErr = err
			if strings.Contains(err.Error(), "quota") {
				break
			}
			continue
		}

		raw := fmt.Sprintf("%s.%s.orig.srt", base, lang.code)
		if err := os.WriteFile(raw, data, 0o644); err != nil {
			return "", err
		}

		if s.HashMatch {
			step(fmt.Sprintf("sous-titres %s faits pour ce fichier exact (%s), synchronisation de contrôle", lang.title, s.Release))
		} else {
			step(fmt.Sprintf("synchronisation %s sur l'audio (%s)", lang.title, s.Release))
		}
		if err := media.Sync(video, raw, final); err != nil {
			if !errors.Is(err, media.ErrNoSyncTool) {
				warn("synchronisation %s échouée, sous-titres gardés tels quels: %v", lang.title, firstLine(err))
			}
			if err := os.Rename(raw, final); err != nil {
				return "", err
			}
			return final, nil
		}
		os.Remove(raw)
		return final, nil
	}
	if lastErr == nil {
		lastErr = errors.New("téléchargement impossible")
	}
	return "", lastErr
}

func step(msg string) { fmt.Printf("  %s %s\n", dimStyle.Render("…"), msg) }
func warn(format string, args ...any) {
	fmt.Printf("  %s %s\n", warnStyle.Render("!"), fmt.Sprintf(format, args...))
}

func firstLine(err error) string {
	s, _, _ := strings.Cut(err.Error(), "\n")
	return s
}

func sanitize(name string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '-'
		}
		return r
	}, name)
}

func sameFile(a, b string) bool {
	sa, err1 := os.Stat(a)
	sb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(sa, sb)
}
