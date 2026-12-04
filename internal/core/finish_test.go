package core

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/abroudoux/todown/internal/media"
	"github.com/abroudoux/todown/internal/opensubtitles"
	"github.com/abroudoux/todown/internal/secrets"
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

// makeEpisodes writes small but hashable videos (noise keeps them ≥ 128 Ko; each a different
// size) under root at the given relative paths. Skipped without ffmpeg.
func makeEpisodes(t *testing.T, root string, rel ...string) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg absent")
	}
	for i, r := range rel {
		v := filepath.Join(root, r)
		os.MkdirAll(filepath.Dir(v), 0o755)
		out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
			"-f", "lavfi", "-i", fmt.Sprintf("testsrc=duration=%d:size=320x240:rate=24", 2+i),
			"-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=%d:duration=%d", 440+100*i, 2+i),
			"-vf", "noise=alls=60:allf=t", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-shortest", v).CombinedOutput()
		if err != nil {
			t.Fatalf("ffmpeg: %v\n%s", err, out)
		}
	}
}

// fakeSubtitles answers OpenSubtitles searches with no result, or with a
// quota error for the hashes in quota; it records the search queries.
type fakeSubtitles struct {
	mu      sync.Mutex
	quota   map[string]bool
	queries []url.Values
}

func (f *fakeSubtitles) install(t *testing.T, c *Core) {
	t.Helper()
	if err := secrets.SetAPIKey("clé-de-test"); err != nil {
		t.Fatal(err)
	}
	c.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/subtitles") {
			return reply(404, "{}"), nil
		}
		q := r.URL.Query()
		f.mu.Lock()
		f.queries = append(f.queries, q)
		quota := f.quota[q.Get("moviehash")]
		f.mu.Unlock()
		if quota {
			return reply(http.StatusTooManyRequests, "{}"), nil
		}
		return reply(200, `{"data":[]}`), nil
	})}
}

func (f *fakeSubtitles) searched(hash string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, q := range f.queries {
		if q.Get("moviehash") == hash {
			n++
		}
	}
	return n
}

func mkvsIn(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".mkv" {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

func TestFinishEpisodesMakesOneMkvEach(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	(&fakeSubtitles{}).install(t, c)
	src := filepath.Join(t.TempDir(), "Fanny.och.Alexander.1982.TV")
	videos := []string{"E01.Del.1.1080p.BluRay.x264.mp4", "E02.Del.2.1080p.BluRay.x264.mp4", "Extras/E03 Del 3 [1080p].mp4"}
	makeEpisodes(t, src, videos...)
	out := filepath.Join(t.TempDir(), "films")

	dir, err := c.Finish(context.Background(), Film{Title: "Fanny och Alexander", Year: 1982, IMDbID: "tt0083922", Source: src, OutDir: out, Videos: videos})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(out, "(1982) Fanny och Alexander"); dir != want {
		t.Fatalf("dossier %q, attendu %q", dir, want)
	}
	got := mkvsIn(t, dir)
	want := []string{"E01 Del 1.mkv", "E02 Del 2.mkv", "E03 Del 3.mkv"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf(".mkv %q, attendu %q", got, want)
	}
}

func TestEpisodeNamesNeverCollide(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	(&fakeSubtitles{}).install(t, c)
	src := filepath.Join(t.TempDir(), "Serie")
	videos := []string{"Ep 1 [1080p].mp4", "Ep 1 [720p].mp4"}
	makeEpisodes(t, src, videos...)

	dir, err := c.Finish(context.Background(), Film{Title: "Serie", Year: 2001, Source: src, OutDir: t.TempDir(), Videos: videos})
	if err != nil {
		t.Fatal(err)
	}
	if got := mkvsIn(t, dir); strings.Join(got, "|") != "Ep 1 (2).mkv|Ep 1.mkv" {
		t.Fatalf(".mkv %q, attendu Ep 1.mkv et Ep 1 (2).mkv", got)
	}
}

func TestEpisodesResumeAfterQuota(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	src := filepath.Join(t.TempDir(), "Serie")
	videos := []string{"S01E01.mp4", "S01E02.mp4", "S01E03.mp4"}
	makeEpisodes(t, src, videos...)
	var hashes []string
	for _, v := range videos {
		h, err := opensubtitles.Hash(filepath.Join(src, v))
		if err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, h)
	}
	subs := &fakeSubtitles{quota: map[string]bool{hashes[1]: true}}
	subs.install(t, c)
	f := Film{Title: "Serie", Year: 2001, Source: src, OutDir: t.TempDir(), Videos: videos}
	dir := filepath.Join(f.OutDir, "(2001) Serie")

	_, err := c.Finish(context.Background(), f)
	var quota *opensubtitles.QuotaError
	if !errors.As(err, &quota) {
		t.Fatalf("erreur %v, attendu *opensubtitles.QuotaError", err)
	}
	if got := mkvsIn(t, dir); strings.Join(got, "|") != "S01E01.mkv" {
		t.Fatalf("après le quota: %q, attendu seulement S01E01.mkv", got)
	}
	first := subs.searched(hashes[0])

	subs.mu.Lock()
	subs.quota = nil
	subs.mu.Unlock()
	got, err := c.Finish(context.Background(), f)
	if err != nil || got != dir {
		t.Fatalf("reprise: %q, %v", got, err)
	}
	if got := mkvsIn(t, dir); strings.Join(got, "|") != "S01E01.mkv|S01E02.mkv|S01E03.mkv" {
		t.Fatalf("après la reprise: %q", got)
	}
	if subs.searched(hashes[0]) != first {
		t.Fatal("la 1re vidéo, déjà faite, a été refaite")
	}
}

func TestEpisodeSubtitlesByHashOnly(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	subs := &fakeSubtitles{}
	subs.install(t, c)
	src := filepath.Join(t.TempDir(), "Serie")
	makeEpisodes(t, src, "S01E01.mp4", "S01E02.mp4")

	if _, err := c.Finish(context.Background(), Film{Title: "Fanny och Alexander", Year: 1982, IMDbID: "tt0083922", Source: src, OutDir: t.TempDir(), Videos: []string{"S01E01.mp4", "S01E02.mp4"}}); err != nil {
		t.Fatal(err)
	}
	if len(subs.queries) == 0 {
		t.Fatal("aucune recherche de sous-titres")
	}
	for _, q := range subs.queries {
		if q.Get("imdb_id") != "" || q.Get("query") != "" || q.Get("year") != "" || q.Get("moviehash") == "" {
			t.Fatalf("recherche %v : attendu l'empreinte seule", q)
		}
	}
}

func TestEpisodeName(t *testing.T) {
	for in, want := range map[string]string{
		"Ep 1 [1080p].mp4":                      "Ep 1",
		"Ep 1 (720p).mkv":                       "Ep 1",
		"E01.Del.1.1080p.BluRay.x264.mp4":       "E01 Del 1",
		"Show.S01E02.2160p.WEBRip.x265-YTS.mkv": "Show S01E02",
		"Partie 2 (1982).avi":                   "Partie 2 (1982)",
	} {
		if got := episodeName(in); got != want {
			t.Errorf("episodeName(%q) = %q, attendu %q", in, got, want)
		}
	}
}

// A remux interrupted by a stopped host leaves only its partial file: the
// episode is made again on resume and the partial file goes away.
func TestEpisodeRemadeAfterInterruptedRemux(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	(&fakeSubtitles{}).install(t, c)
	src := filepath.Join(t.TempDir(), "Serie")
	makeEpisodes(t, src, "S01E01.mp4", "S01E02.mp4")
	f := Film{Title: "Serie", Year: 2001, Source: src, OutDir: t.TempDir(), Videos: []string{"S01E01.mp4", "S01E02.mp4"}}
	dir := filepath.Join(f.OutDir, "(2001) Serie")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "S01E01.mkv.part.mkv"), []byte("tronqué"), 0o644)
	// Left by an earlier run whose names differ (videos chosen again).
	os.WriteFile(filepath.Join(dir, "Ancien.mkv.part.mkv"), []byte("tronqué"), 0o644)

	if _, err := c.Finish(context.Background(), f); err != nil {
		t.Fatal(err)
	}
	if got := mkvsIn(t, dir); strings.Join(got, "|") != "S01E01.mkv|S01E02.mkv" {
		t.Fatalf(".mkv %q, attendu S01E01 et S01E02", got)
	}
	if st, err := os.Stat(filepath.Join(dir, "S01E01.mkv")); err != nil || st.Size() < 1000 {
		t.Fatalf("S01E01.mkv non refait: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.part.mkv")); len(left) > 0 {
		t.Fatalf("fichiers partiels restés: %q", left)
	}
}

func TestFinishUsesTheChosenVideo(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	(&fakeSubtitles{}).install(t, c)
	src := filepath.Join(t.TempDir(), "torrent")
	makeEpisodes(t, src, "film.mp4", "big.mkv")
	f, err := os.OpenFile(filepath.Join(src, "big.mkv"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.Write(make([]byte, 1<<20)) // the biggest file is not the chosen one
	f.Close()
	out := filepath.Join(t.TempDir(), "films")

	got, err := c.Finish(context.Background(), Film{Title: "Film", Year: 1970, Source: src, OutDir: out, Videos: []string{"film.mp4"}})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(out, filmName("Film", 1970, media.Duration(filepath.Join(src, "film.mp4")))+".mkv")
	if got != want {
		t.Fatalf("sortie %q, attendue %q", got, want)
	}
	if _, err := os.Stat(got); err != nil {
		t.Fatal(err)
	}
	if mk := mkvsIn(t, out); len(mk) != 1 {
		t.Fatalf(".mkv dans %s : %q", out, mk)
	}
	// film.mp4 lasts 2 s, big.mkv (the biggest file) 3 s: the output must
	// come from the chosen clip.
	chosen, other := media.Duration(filepath.Join(src, "film.mp4")), media.Duration(filepath.Join(src, "big.mkv"))
	d := media.Duration(got)
	if diff := d - chosen; diff < -300*time.Millisecond || diff > 300*time.Millisecond || other-chosen < time.Second {
		t.Fatalf("durée de sortie %v, attendue celle de film.mp4 (%v), pas de big.mkv (%v)", d, chosen, other)
	}
}
