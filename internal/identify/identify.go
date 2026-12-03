// Package identify recognizes which film a torrent holds, from its metadata
// (.nfo, archive.org _meta.xml, torrent comment), its name or archive.org, and
// resolves it to a film through Letterboxd or YTS.
package identify

import (
	"context"
	"net/http"

	"github.com/abroudoux/todown/internal/letterboxd"
	"github.com/abroudoux/todown/internal/yts"
)

// Guess is what a source tells about the film. From is where it comes from:
// "torrent", "archive.org", "contenu" or "nom".
type Guess struct {
	IMDbID, Title string
	Year          int
	From          string
}

func (g Guess) empty() bool { return g.IMDbID == "" && g.Title == "" }

// Film is a recognized film.
type Film struct {
	Title      string
	Year       int
	IMDbID     string
	Poster     string
	Letterboxd string // Letterboxd page, empty when the film was only found on YTS
}

var (
	// LetterboxdIMDbURL, followed by an IMDb ID and "/", redirects to the film's page.
	LetterboxdIMDbURL = "https://letterboxd.com/imdb/"
	// YTSBaseURL is the YTS API used to find a film by title and year.
	YTSBaseURL = yts.BaseURL
)

// Best returns the first guess with an IMDb ID, otherwise the first with a
// title and a year, otherwise the first non-empty one.
func Best(gs ...Guess) Guess {
	for _, g := range gs {
		if g.IMDbID != "" {
			return g
		}
	}
	for _, g := range gs {
		if g.Title != "" && g.Year != 0 {
			return g
		}
	}
	for _, g := range gs {
		if !g.empty() {
			return g
		}
	}
	return Guess{}
}

// Resolve turns a guess into a film: by its IMDb ID on Letterboxd, otherwise
// by title and year on YTS (then Letterboxd by the IMDb ID YTS gives). It
// reports false when nothing matches.
func Resolve(ctx context.Context, hc *http.Client, g Guess) (Film, bool) {
	hc = withContext(ctx, hc)
	if g.IMDbID != "" {
		if f, ok := fromLetterboxd(hc, g.IMDbID); ok {
			return f, true
		}
	}
	if g.Title == "" || g.Year == 0 {
		return Film{}, false
	}
	c := yts.New(hc)
	c.BaseURL = YTSBaseURL
	m, err := c.Find(g.Title, g.Year, g.IMDbID)
	if err != nil || m == nil {
		return Film{}, false
	}
	if m.IMDbCode != "" && m.IMDbCode != g.IMDbID {
		if f, ok := fromLetterboxd(hc, m.IMDbCode); ok {
			return f, true
		}
	}
	return Film{Title: m.Title, Year: m.Year, IMDbID: m.IMDbCode, Poster: m.Cover}, true
}

func fromLetterboxd(hc *http.Client, imdbID string) (Film, bool) {
	page := LetterboxdIMDbURL + imdbID + "/"
	lf, err := letterboxd.Fetch(hc, page)
	if err != nil || lf.Title == "" {
		return Film{}, false
	}
	if lf.IMDbID == "" {
		lf.IMDbID = imdbID
	}
	return Film{Title: lf.Title, Year: lf.Year, IMDbID: lf.IMDbID, Poster: lf.Poster, Letterboxd: page}, true
}

// withContext returns a copy of hc whose requests carry ctx, since the
// letterboxd and yts clients do not take one.
func withContext(ctx context.Context, hc *http.Client) *http.Client {
	if hc == nil {
		hc = http.DefaultClient
	}
	c := *hc
	base := c.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	c.Transport = ctxTransport{ctx: ctx, base: base}
	return &c
}

type ctxTransport struct {
	ctx  context.Context
	base http.RoundTripper
}

func (t ctxTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return t.base.RoundTrip(r.WithContext(t.ctx))
}
