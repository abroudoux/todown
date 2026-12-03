package identify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestFromTextNfo(t *testing.T) {
	nfo := `
   ███ FANNY AND ALEXANDER ███
   IMDb ......: https://www.imdb.com/title/tt0083922/
   Size ......: 4.2 GB
`
	g := FromText(nfo)
	if g.IMDbID != "tt0083922" {
		t.Fatalf("IMDbID = %q, want tt0083922", g.IMDbID)
	}
	if g.From != "contenu" {
		t.Errorf("From = %q, want contenu", g.From)
	}
	// A longer digit run is not an IMDb ID.
	if g := FromText("ref tt012345678901 ici"); g.IMDbID != "" {
		t.Errorf("IMDbID = %q, want empty", g.IMDbID)
	}
	if g := FromText("rien du tout"); g != (Guess{}) {
		t.Errorf("FromText(rien) = %+v, want empty", g)
	}
}

func TestFromTextArchiveMeta(t *testing.T) {
	meta := `<?xml version="1.0" encoding="UTF-8"?>
<metadata>
  <identifier>fanny-and-alexander-complete-tv-version-1982_202511</identifier>
  <mediatype>movies</mediatype>
  <title>Fanny &amp; Alexander (complete TV version)</title>
  <date>1982-12-17</date>
  <external-identifier>urn:imdb:tt0083922</external-identifier>
</metadata>`
	g := FromText(meta)
	if g.IMDbID != "tt0083922" || g.Title != "Fanny & Alexander (complete TV version)" || g.Year != 1982 {
		t.Fatalf("FromText(meta) = %+v", g)
	}

	g = FromText(`<metadata><title>Nosferatu</title><year>1922</year></metadata>`)
	if g.Title != "Nosferatu" || g.Year != 1922 || g.IMDbID != "" {
		t.Fatalf("FromText(year) = %+v", g)
	}
}

func TestFromName(t *testing.T) {
	for _, tc := range []struct {
		name, title string
		year        int
		contains    bool
	}{
		{"Fanny.and.Alexander.1982.1080p.BluRay.x264-YTS", "Fanny and Alexander", 1982, false},
		{"fanny-and-alexander-complete-tv-version-1982_202511", "Fanny And Alexander", 1982, true},
		{"Nom sans année", "Nom sans année", 0, false},
		{"The Matrix (1999) [1080p] [BluRay] [5.1] [YTS.MX]", "The Matrix", 1999, false},
		{"2001.A.Space.Odyssey.1968.2160p.UHD.BluRay.x265", "2001 A Space Odyssey", 1968, false},
		{"Blade.Runner.2049.2017.1080p.WEBRip", "Blade Runner 2049", 2017, false},
		{"Heat.1995.mkv", "Heat", 1995, false},
		{"Some.Movie.720p.WEB-DL.x264", "Some Movie", 0, false},
		{"[YTS] Le Samouraï (1967)", "Le Samouraï", 1967, false},
	} {
		g := FromName(tc.name)
		okTitle := g.Title == tc.title
		if tc.contains {
			okTitle = strings.Contains(g.Title, tc.title)
		}
		if !okTitle || g.Year != tc.year || g.From != "nom" {
			t.Errorf("FromName(%q) = %+v, want title %q year %d", tc.name, g, tc.title, tc.year)
		}
		if got := CleanName(tc.name); got != g.Title {
			t.Errorf("CleanName(%q) = %q, want %q", tc.name, got, g.Title)
		}
	}
	if g := FromName(""); g != (Guess{}) {
		t.Errorf("FromName(\"\") = %+v, want empty", g)
	}
}

func TestArchiveOrg(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/metadata/fanny-1982":
			w.Write([]byte(`{"metadata":{"identifier":"fanny-1982","title":"Fanny och Alexander","date":"1982-12-17","external-identifier":["urn:oclc:123","urn:imdb:tt0083922"]}}`))
		case "/metadata/nosferatu":
			w.Write([]byte(`{"metadata":{"identifier":"nosferatu","title":["Nosferatu"],"year":"1922","external-identifier":"urn:imdb:tt0013442"}}`))
		default:
			w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	old := ArchiveURL
	ArchiveURL = srv.URL + "/metadata/"
	defer func() { ArchiveURL = old }()

	g, err := ArchiveOrg(context.Background(), srv.Client(), "fanny-1982")
	if err != nil {
		t.Fatal(err)
	}
	if g != (Guess{IMDbID: "tt0083922", Title: "Fanny och Alexander", Year: 1982, From: "archive.org"}) {
		t.Fatalf("ArchiveOrg = %+v", g)
	}
	g, err = ArchiveOrg(context.Background(), srv.Client(), "nosferatu")
	if err != nil || g.IMDbID != "tt0013442" || g.Title != "Nosferatu" || g.Year != 1922 {
		t.Fatalf("ArchiveOrg(nosferatu) = %+v, %v", g, err)
	}
	if _, err := ArchiveOrg(context.Background(), srv.Client(), "inconnu"); err == nil {
		t.Fatal("ArchiveOrg(inconnu): want an error")
	}
}

// fakeWeb serves letterboxd.com and the YTS API from one httptest server, and
// returns a client whose transport sends every request to it (letterboxd.Fetch
// only accepts letterboxd.com URLs).
func fakeWeb(t *testing.T, ytsMovies string) (*http.Client, *[]string) {
	t.Helper()
	var hits []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.Host+r.URL.Path)
		switch {
		case r.Host == "letterboxd.com" && r.URL.Path == "/imdb/tt0083922/":
			http.Redirect(w, r, "/film/fanny-and-alexander/", http.StatusFound)
		case r.Host == "letterboxd.com" && r.URL.Path == "/film/fanny-and-alexander/":
			w.Write([]byte(`<html><head><meta property="og:title" content="Fanny and Alexander (1982)" />
<script>{"image":"https://a.ltrbxd.com/resized/film-poster/fanny.jpg"}</script></head>
<body><a href="http://www.imdb.com/title/tt0083922/maindetails">IMDb</a></body></html>`))
		case r.Host == "yts.test" && r.URL.Path == "/api/v2/list_movies.json":
			w.Write([]byte(`{"status":"ok","data":{"movie_count":1,"movies":` + ytsMovies + `}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	target, _ := url.Parse(srv.URL)
	base := srv.Client().Transport
	hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.Host = r.URL.Host
		r.URL.Scheme = target.Scheme
		r.URL.Host = target.Host
		return base.RoundTrip(r)
	})}

	oldYTS := YTSBaseURL
	YTSBaseURL = "http://yts.test/api/v2/"
	t.Cleanup(func() { YTSBaseURL = oldYTS })
	return hc, &hits
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestResolveByIMDb(t *testing.T) {
	hc, hits := fakeWeb(t, `[]`)
	f, ok := Resolve(context.Background(), hc, Guess{IMDbID: "tt0083922", From: "contenu"})
	if !ok {
		t.Fatalf("Resolve: not found (hits %v)", *hits)
	}
	want := Film{Title: "Fanny and Alexander", Year: 1982, IMDbID: "tt0083922",
		Poster: "https://a.ltrbxd.com/resized/film-poster/fanny.jpg", Letterboxd: "https://letterboxd.com/imdb/tt0083922/"}
	if f != want {
		t.Fatalf("Resolve = %+v, want %+v", f, want)
	}
}

func TestResolveByTitle(t *testing.T) {
	movies, _ := json.Marshal([]map[string]any{{"title": "Fanny and Alexander", "year": 1982, "imdb_code": "tt0083922", "medium_cover_image": "https://yts/cover.jpg"}})
	hc, hits := fakeWeb(t, string(movies))
	f, ok := Resolve(context.Background(), hc, FromName("Fanny.and.Alexander.1982.1080p.BluRay.x264-YTS"))
	if !ok || f.IMDbID != "tt0083922" || f.Poster != "https://a.ltrbxd.com/resized/film-poster/fanny.jpg" || f.Title != "Fanny and Alexander" || f.Year != 1982 {
		t.Fatalf("Resolve = %+v, %v (hits %v)", f, ok, *hits)
	}

	// Letterboxd unknown for this IMDb ID: the YTS film is still a match.
	movies, _ = json.Marshal([]map[string]any{{"title": "Heat", "year": 1995, "imdb_code": "tt0113277", "medium_cover_image": "https://yts/heat.jpg"}})
	hc, _ = fakeWeb(t, string(movies))
	f, ok = Resolve(context.Background(), hc, Guess{Title: "Heat", Year: 1995, From: "nom"})
	if !ok || f != (Film{Title: "Heat", Year: 1995, IMDbID: "tt0113277", Poster: "https://yts/heat.jpg"}) {
		t.Fatalf("Resolve(Heat) = %+v, %v", f, ok)
	}
}

func TestIdentifyNothingFound(t *testing.T) {
	if g := Best(); g != (Guess{}) {
		t.Errorf("Best() = %+v", g)
	}
	if g := Best(Guess{}, Guess{From: "nom"}); g.Title != "" || g.IMDbID != "" {
		t.Errorf("Best(vides) = %+v", g)
	}
	hc, hits := fakeWeb(t, `[]`)
	if f, ok := Resolve(context.Background(), hc, Guess{}); ok {
		t.Errorf("Resolve(vide) = %+v, true", f)
	}
	if len(*hits) != 0 {
		t.Errorf("Resolve(vide) made requests: %v", *hits)
	}
	if f, ok := Resolve(context.Background(), hc, Guess{Title: "Inconnu", Year: 2001}); ok {
		t.Errorf("Resolve(inconnu) = %+v, true", f)
	}
	if f, ok := Resolve(context.Background(), hc, Guess{IMDbID: "tt9999999"}); ok {
		t.Errorf("Resolve(tt9999999) = %+v, true", f)
	}
}

func TestBest(t *testing.T) {
	name := Guess{Title: "Fanny", Year: 1982, From: "nom"}
	text := Guess{IMDbID: "tt0083922", From: "contenu"}
	titleOnly := Guess{Title: "Fanny", From: "torrent"}
	if g := Best(titleOnly, name, text); g != text {
		t.Errorf("Best = %+v, want the IMDb guess", g)
	}
	if g := Best(titleOnly, name); g != name {
		t.Errorf("Best = %+v, want the title+year guess", g)
	}
	if g := Best(Guess{}, titleOnly); g != titleOnly {
		t.Errorf("Best = %+v, want the first non-empty guess", g)
	}
}
