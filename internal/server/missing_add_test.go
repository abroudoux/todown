package server

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abroudoux/todown/internal/archive"
	"github.com/abroudoux/todown/internal/core"
	"github.com/abroudoux/todown/internal/engine/enginetest"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/lists"
)

type webFunc func(*http.Request) (*http.Response, error)

func (f webFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A film of « Non téléchargés » added from the app goes to its list folder
// and leaves the list of films not downloaded.
func TestMissingAddRoute(t *testing.T) {
	isolate(t)
	const id = "nosferatu-1922"
	old := archive.BaseURL
	archive.BaseURL = "https://archive.test"
	t.Cleanup(func() { archive.BaseURL = old })
	p, h := writeTorrent(t, id)
	data, _ := os.ReadFile(p)
	pages := map[string]string{
		"letterboxd.com/film/nosferatu/": `<meta property="og:title" content="Nosferatu (1922)">`,
		"archive.test/metadata/" + id: `{"metadata":{"title":"Nosferatu","year":"1922"},
"files":[{"name":"clip.mp4","source":"original","height":"720","length":"3000"}]}`,
		"archive.test/download/" + id + "/" + id + "_archive.torrent": string(data),
	}
	c := newCore(t, enginetest.New())
	c.HTTP = &http.Client{Transport: webFunc(func(r *http.Request) (*http.Response, error) {
		body, ok := pages[r.URL.Host+r.URL.Path]
		code := http.StatusOK
		if !ok {
			code = http.StatusNotFound
		}
		return &http.Response{StatusCode: code, Status: http.StatusText(code), Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})}
	const u = "https://letterboxd.com/u/list/muets/"
	dir := filepath.Join(t.TempDir(), "Muets")
	lists.Update(func(s *lists.Store) error {
		s.Missing = []lists.Missing{{Slug: "nosferatu", Name: "Nosferatu (1922)", List: "Muets", URL: u,
			Reason: "Trouvé sur Internet Archive, à vérifier", Film: "https://letterboxd.com/film/nosferatu/", Dir: dir, Archive: "ia:" + id}}
		return nil
	})
	r := start(t, &Server{Core: c})

	code, body := r.call(t, "POST", "missing-add", map[string]string{"id": u + "/inconnu", "hash": "ia:" + id})
	var e map[string]string
	if code < 400 || json.Unmarshal(body, &e) != nil || e["error"] == "" {
		t.Fatalf("missing-add inconnu = %d %s", code, body)
	}

	code, body = r.call(t, "POST", "missing-add", map[string]string{"id": u + "/nosferatu", "hash": "ia:" + id})
	var j core.APIJob
	if code != 200 || json.Unmarshal(body, &j) != nil || j.Hash != h {
		t.Fatalf("missing-add = %d %s", code, body)
	}
	if l, _ := jobs.List(); len(l) != 1 || l[0].OutDir != dir {
		t.Fatalf("jobs = %+v", l)
	}
	if s, _ := lists.Load(); len(s.Missing) != 0 {
		t.Fatalf("non téléchargés = %+v", s.Missing)
	}
}
