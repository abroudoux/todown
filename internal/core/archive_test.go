package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/abroudoux/todown/internal/archive"
	"github.com/abroudoux/todown/internal/yts"
)

const (
	nosfLink = "https://letterboxd.com/film/nosferatu/"
	nosfID   = "nosferatu-1922"
	ytsList  = "movies-api.accel.li/api/v2/list_movies.json"
)

// archiveWeb is newWeb with archive.org at archive.test, YTS without the film
// and the Letterboxd page of Nosferatu (1922, 94 min).
func archiveWeb(t *testing.T, c *Core) *web {
	t.Helper()
	w := newWeb(t, c)
	old := archive.BaseURL
	archive.BaseURL = "https://archive.test"
	t.Cleanup(func() { archive.BaseURL = old })
	w.set(ytsList, `{"status":"ok","data":{"movie_count":0,"movies":[]}}`)
	w.set("letterboxd.com/film/nosferatu/", `<html><head><meta property="og:title" content="Nosferatu (1922)" />
<script>{"image":"https://a.ltrbxd.com/resized/film-poster/nosf.jpg"}</script></head>
<body><a href="http://www.imdb.com/title/tt0013442/maindetails">IMDb</a>
<p class="text-footer">94&nbsp;mins</p></body></html>`)
	return w
}

type iaFile struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Height string `json:"height,omitempty"`
	Length string `json:"length,omitempty"`
	Size   string `json:"size,omitempty"`
}

// setItem serves the search (one hit) and the metadata of item id.
func setItem(t *testing.T, w *web, id, title string, files []iaFile) {
	t.Helper()
	w.set("archive.test/advancedsearch.php", `{"response":{"docs":[{"identifier":"`+id+`","title":"`+title+`","year":"1922","downloads":10}]}}`)
	setMeta(t, w, id, title, files)
}

func setMeta(t *testing.T, w *web, id, title string, files []iaFile) {
	t.Helper()
	b, err := json.Marshal(map[string]any{"metadata": map[string]string{"title": title, "year": "1922"}, "files": files})
	if err != nil {
		t.Fatal(err)
	}
	w.set("archive.test/metadata/"+id, string(b))
}

func TestResolveFallsBackToArchive(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, nil)
	w := archiveWeb(t, c)
	setItem(t, w, nosfID, "Nosferatu", []iaFile{{Name: "nosferatu.mp4", Source: "original", Height: "720", Length: "5640", Size: "1503238553"}})
	r, err := c.Resolve(nosfLink)
	if err != nil {
		t.Fatal(err)
	}
	f := r.Film
	if f.Title != "Nosferatu" || f.Year != 1922 || f.IMDbID != "tt0013442" || len(f.Torrents) != 1 {
		t.Fatalf("film = %+v", f)
	}
	v := f.Torrents[0]
	want := APITorrent{Hash: "ia:" + nosfID, Quality: "720p", Size: "1.40 GB", Origin: "archive",
		Page: "https://archive.test/details/" + nosfID, Sure: true}
	if v != want {
		t.Fatalf("version = %+v, attendu %+v", v, want)
	}
	if f.Default != "ia:"+nosfID {
		t.Fatalf("défaut = %q", f.Default)
	}
}

func TestResolveProposedIsNotDefault(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, nil)
	w := archiveWeb(t, c)
	// The runtime is far from Letterboxd's: found by the title only.
	setItem(t, w, nosfID, "Nosferatu", []iaFile{{Name: "nosferatu.mp4", Source: "original", Height: "480", Length: "3000", Size: "891289600"}})
	r, err := c.Resolve(nosfLink)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Film.Torrents) != 1 {
		t.Fatalf("versions = %+v", r.Film.Torrents)
	}
	v := r.Film.Torrents[0]
	if v.Sure || v.Note != "Trouvé par le titre sur Internet Archive : vérifie que c'est le bon film" || v.Size != "850.00 MB" {
		t.Fatalf("version = %+v", v)
	}
	if r.Film.Default != "" {
		t.Fatalf("défaut = %q, une version proposée n'est jamais choisie d'avance", r.Film.Default)
	}
}

func TestResolveYTSFirst(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, nil)
	w := archiveWeb(t, c)
	w.set(ytsList, ytsAnswer("https://yts.example/torrent/download/x"))
	w.set("letterboxd.com/film/faces/", filmPage)
	r, err := c.Resolve("https://letterboxd.com/film/faces/")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Film.Torrents) != 2 || r.Film.Torrents[0].Origin != "yts" {
		t.Fatalf("versions = %+v", r.Film.Torrents)
	}
	for _, h := range w.hitList() {
		if strings.HasPrefix(h, "archive.test") {
			t.Fatalf("archive.org interrogé alors que YTS a le film: %v", w.hitList())
		}
	}
}

func TestResolveArchiveDownIsNotFound(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, nil)
	w := archiveWeb(t, c)
	old := archiveBudget
	archiveBudget = 50 * time.Millisecond
	t.Cleanup(func() { archiveBudget = old })
	release := w.hold("archive.test/advancedsearch.php")
	defer release()
	done := make(chan error, 1)
	go func() {
		_, err := c.Resolve(nosfLink)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, yts.ErrNotFound) {
			t.Fatalf("err = %v, attendu l'erreur de YTS", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Resolve attend archive.org au-delà du délai")
	}
}

// iaTorrent writes the .torrent of item id (its files in a folder named id)
// and serves it at archive.TorrentURL.
func iaTorrent(t *testing.T, w *web, id string, files []tfile) (data []byte, hash string) {
	t.Helper()
	p, h := writeTorrent(t, id, "http://bt1.archive.org:6969/announce", "", files)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	w.set("archive.test/download/"+id+"/"+id+"_archive.torrent", string(data))
	return data, h
}

func TestStartArchiveWantsOnlyChosenFiles(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	w := archiveWeb(t, c)
	setMeta(t, w, nosfID, "Nosferatu", []iaFile{
		{Name: "film.mp4", Source: "original", Height: "720", Length: "5640", Size: "1000"},
		{Name: "film.ogv", Source: "derivative", Height: "480", Length: "5640", Size: "500"},
	})
	_, h := iaTorrent(t, w, nosfID, []tfile{
		{[]string{"film.ogv"}, 500 * mb},
		{[]string{"film.mp4"}, 1000 * mb},
		{[]string{nosfID + "_meta.xml"}, 2048},
	})
	out := filepath.Join(t.TempDir(), "liste")
	j, err := c.AddTo(nosfLink, "ia:"+nosfID, out)
	if err != nil {
		t.Fatal(err)
	}
	if j.Hash != h || j.State != "pending" || j.Name != "Nosferatu (1922)" {
		t.Fatalf("job = %+v", j)
	}
	got := job(t, h)
	if !reflect.DeepEqual(got.Videos, []string{"film.mp4"}) || !reflect.DeepEqual(got.Wanted, []int{1}) {
		t.Fatalf("Videos = %v, Wanted = %v", got.Videos, got.Wanted)
	}
	if got.Title != "Nosferatu" || got.Year != 1922 || got.IMDbID != "tt0013442" || got.OutDir != out ||
		got.DownloadDir != downloadsDir(out) || got.Size != 1000*mb || !got.InEngine {
		t.Fatalf("job enregistré = %+v", got)
	}
	if len(eng.added) != 1 || eng.added[0].kind != "metainfo" || eng.added[0].dir != downloadsDir(out) {
		t.Fatalf("ajouts = %+v", eng.added)
	}
	if !reflect.DeepEqual(eng.wanted[h], []int{1}) {
		t.Fatalf("fichiers voulus = %v", eng.wanted[h])
	}
	if eng.limits[h] != c.UploadKBps {
		t.Fatalf("envoi non limité: %v", eng.limits)
	}
	if _, err := os.Stat(filepath.Join(torrentsDir(), h+".torrent")); !os.IsNotExist(err) {
		t.Fatal(".torrent gardé alors que le moteur l'a")
	}
}

func TestStartArchiveQueuedForTheHost(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, nil) // not the host
	w := archiveWeb(t, c)
	setMeta(t, w, nosfID, "Nosferatu", []iaFile{{Name: "film.mp4", Source: "original", Height: "720", Length: "5640"}})
	data, h := iaTorrent(t, w, nosfID, []tfile{{[]string{"film.mp4"}, 1000 * mb}, {[]string{nosfID + "_meta.xml"}, 2048}})
	if _, err := c.AddTo(nosfLink, "ia:"+nosfID, ""); err != nil {
		t.Fatal(err)
	}
	got := job(t, h)
	if got.Source != filepath.Join(torrentsDir(), h+".torrent") || got.InEngine || !reflect.DeepEqual(got.Wanted, []int{0}) {
		t.Fatalf("job = %+v", got)
	}
	if b, err := os.ReadFile(got.Source); err != nil || string(b) != string(data) {
		t.Fatalf(".torrent non gardé pour l'hôte: %v", err)
	}
}

func TestStartArchiveMapsNestedNames(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	w := archiveWeb(t, c)
	setMeta(t, w, nosfID, "Nosferatu", []iaFile{
		{Name: "Disc 1/Épisode 1.mp4", Source: "original", Height: "720", Length: "3000"},
		{Name: "Disc 1/Épisode 2.mp4", Source: "original", Height: "720", Length: "2640"},
	})
	_, h := iaTorrent(t, w, nosfID, []tfile{
		{[]string{"Disc 1", "Épisode 2.mp4"}, 700 * mb},
		{[]string{nosfID + "_meta.xml"}, 2048},
		{[]string{"Disc 1", "Épisode 1.mp4"}, 800 * mb},
	})
	if _, err := c.AddTo(nosfLink, "ia:"+nosfID, ""); err != nil {
		t.Fatal(err)
	}
	got := job(t, h)
	if !reflect.DeepEqual(got.Videos, []string{"Disc 1/Épisode 1.mp4", "Disc 1/Épisode 2.mp4"}) ||
		!reflect.DeepEqual(got.Wanted, []int{2, 0}) || got.Size != 1500*mb {
		t.Fatalf("job = %+v", got)
	}
}

func TestStartArchiveMissingFileInTorrent(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	w := archiveWeb(t, c)
	setMeta(t, w, nosfID, "Nosferatu", []iaFile{{Name: "film.mp4", Source: "original", Height: "720", Length: "5640"}})
	iaTorrent(t, w, nosfID, []tfile{{[]string{"autre.mp4"}, 1000 * mb}, {[]string{nosfID + "_meta.xml"}, 2048}})
	if _, err := c.AddTo(nosfLink, "ia:"+nosfID, ""); err == nil || !strings.Contains(err.Error(), "film.mp4") {
		t.Fatalf("err = %v", err)
	}
	if len(eng.added) != 0 {
		t.Fatalf("ajouts = %+v", eng.added)
	}
}

func TestStartArchiveRefusesBelow480(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	w := archiveWeb(t, c)
	setMeta(t, w, nosfID, "Nosferatu", []iaFile{{Name: "film.mp4", Source: "original", Height: "360", Length: "5640"}})
	_, h := iaTorrent(t, w, nosfID, []tfile{{[]string{"film.mp4"}, 1000 * mb}, {[]string{nosfID + "_meta.xml"}, 2048}})
	if _, err := c.AddTo(nosfLink, "ia:"+nosfID, ""); err == nil {
		t.Fatal("une copie en dessous de 480p est téléchargée")
	}
	if jobOf(h).Hash != "" || len(eng.added) != 0 {
		t.Fatalf("job ou ajout sans vidéo valable: %+v", eng.added)
	}
}

func TestStartArchiveNeedsRoom(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	w := archiveWeb(t, c)
	c.minFree = 1 << 62
	setMeta(t, w, nosfID, "Nosferatu", []iaFile{{Name: "film.mp4", Source: "original", Height: "720", Length: "5640"}})
	_, h := iaTorrent(t, w, nosfID, []tfile{{[]string{"film.mp4"}, 1000 * mb}, {[]string{nosfID + "_meta.xml"}, 2048}})
	if _, err := c.AddTo(nosfLink, "ia:"+nosfID, ""); err == nil || !strings.Contains(err.Error(), "pas assez de place") {
		t.Fatalf("err = %v", err)
	}
	if jobOf(h).Hash != "" || len(eng.added) != 0 {
		t.Fatalf("job ou ajout sans place: %+v", eng.added)
	}
}
