package core

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"github.com/abroudoux/todown/internal/engine"
	"github.com/abroudoux/todown/internal/identify"
	"github.com/abroudoux/todown/internal/jobs"
)

const mb = 1 << 20

type tfile struct {
	path []string
	size int64
}

// writeTorrent makes a multi-file .torrent (fake piece hashes, no data) and
// returns its path and info hash.
func writeTorrent(t *testing.T, name, announce, comment string, files []tfile) (string, string) {
	t.Helper()
	info := metainfo.Info{Name: name, PieceLength: 16384}
	var total int64
	for _, f := range files {
		total += f.size
		info.Files = append(info.Files, metainfo.FileInfo{Length: f.size, Path: f.path})
	}
	info.Pieces = make([]byte, 20*((total+16383)/16384))
	ib, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	data, err := bencode.Marshal(metainfo.MetaInfo{InfoBytes: ib, Announce: announce, Comment: comment})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), name+".torrent")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	h, _ := infoHash(data)
	return p, h
}

// web answers the requests of a test by host and path; anything else is a
// 404, so no test ever reaches the network.
type web struct {
	mu    sync.Mutex
	pages map[string]string        // "host/path" → body
	gates map[string]chan struct{} // "host/path" → answered once closed
	hits  []string
}

func newWeb(t *testing.T, c *Core) *web {
	w := &web{pages: map[string]string{}, gates: map[string]chan struct{}{}}
	c.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		w.mu.Lock()
		gate := w.gates[r.URL.Host+r.URL.Path]
		w.mu.Unlock()
		if gate != nil {
			select {
			case <-gate:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		k := r.URL.Host + r.URL.Path
		w.hits = append(w.hits, k)
		if body, ok := w.pages[k]; ok {
			return reply(200, body), nil
		}
		if r.URL.Host == "yts.test" {
			return reply(200, `{"status":"ok","data":{"movie_count":0,"movies":[]}}`), nil
		}
		return reply(404, "not found"), nil
	})}
	oldArchive, oldYTS := identify.ArchiveURL, identify.YTSBaseURL
	identify.ArchiveURL = "https://archive.test/metadata/"
	identify.YTSBaseURL = "https://yts.test/api/v2/"
	t.Cleanup(func() { identify.ArchiveURL, identify.YTSBaseURL = oldArchive, oldYTS })
	// First: stop the analyses still running before the URLs change back.
	t.Cleanup(func() {
		c.tmu.Lock()
		for _, s := range c.sessions {
			s.cancel()
		}
		c.tmu.Unlock()
		c.analyses.Wait()
	})
	return w
}

// hold makes the requests to key wait until the returned func is called.
func (w *web) hold(key string) (release func()) {
	ch := make(chan struct{})
	w.mu.Lock()
	w.gates[key] = ch
	w.mu.Unlock()
	var once sync.Once
	return func() { once.Do(func() { close(ch) }) }
}

func (w *web) hitList() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.hits...)
}

// waitFilm waits for the analysis of h to find its film.
func waitFilm(t *testing.T, c *Core, h string) APITorrentPreview {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		prev, err := c.TorrentPreview(h)
		if err != nil {
			t.Fatal(err)
		}
		if prev.Film != nil {
			return prev
		}
		if time.Now().After(deadline) {
			t.Fatal("film jamais trouvé")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitSearch waits for the analysis of h to end and returns its preview.
func waitSearch(t *testing.T, c *Core, h string) APITorrentPreview {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		prev, err := c.TorrentPreview(h)
		if err != nil {
			t.Fatal(err)
		}
		if !prev.Searching {
			return prev
		}
		if time.Now().After(deadline) {
			t.Fatal("l'analyse ne finit jamais")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (w *web) set(key, body string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pages[key] = body
}

func letterboxdPage(title string, year int, imdb string) string {
	return `<html><head><meta property="og:title" content="` + fmt.Sprintf("%s (%d)", title, year) + `" />
<script>{"image":"https://a.ltrbxd.com/resized/film-poster/` + imdb + `.jpg"}</script></head>
<body><a href="http://www.imdb.com/title/` + imdb + `/maindetails">IMDb</a></body></html>`
}

// fannyTorrent is an archive.org torrent of four episodes.
func fannyTorrent(t *testing.T) (string, string) {
	n := "fanny-and-alexander-1982_202511"
	return writeTorrent(t, n, "http://bt1.archive.org:6969/announce", "", []tfile{
		{[]string{"Fanny Episode 1.mp4"}, 1188 * mb},
		{[]string{"Fanny Episode 2.mp4"}, 886 * mb},
		{[]string{"__ia_thumb.jpg"}, 20 * 1024},
		{[]string{n + "_meta.xml"}, 2 * 1024},
		{[]string{"notes.nfo"}, 1024},
	})
}

func TestOpenTorrentWantsOnlyMetaFiles(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	newWeb(t, c)
	p, h := fannyTorrent(t)

	prev, err := c.OpenTorrent(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if prev.Hash != h || prev.Name != "fanny-and-alexander-1982_202511" || !prev.Searching {
		t.Fatalf("preview = %+v", prev)
	}
	if !reflect.DeepEqual(prev.Videos, []string{"Fanny Episode 1.mp4", "Fanny Episode 2.mp4"}) {
		t.Fatalf("videos = %v", prev.Videos)
	}
	if len(eng.added) != 1 || eng.added[0].kind != "metainfo" || eng.added[0].dir != downloadsDir("") {
		t.Fatalf("ajouts = %+v", eng.added)
	}
	if w := eng.wanted[h]; !reflect.DeepEqual(w, []int{3, 4}) {
		t.Fatalf("fichiers voulus = %v, want only the metadata files [3 4]", w)
	}
	if eng.limits[h] != DefaultUploadKBps {
		t.Fatalf("plafond d'envoi = %d", eng.limits[h])
	}
	if _, err := os.Stat(filepath.Join(torrentsDir(), h+".torrent")); err != nil {
		t.Fatalf(".torrent non gardé: %v", err)
	}
	if l, _ := jobs.List(); len(l) != 0 {
		t.Fatalf("aucun job attendu, got %+v", l)
	}
	// Not a download: neither shown nor followed.
	st, _ := c.Status()
	if len(st.Downloads) != 0 {
		t.Fatalf("le torrent d'analyse ne doit pas être une ligne: %+v", st.Downloads)
	}
	if c.Busy() {
		t.Fatal("une analyse n'occupe pas l'hôte")
	}
	c.CancelTorrent(h)
}

func TestOpenTorrentWithoutMetaFilesWantsNothing(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	w := newWeb(t, c)
	p, h := writeTorrent(t, "Some Film", "http://tracker.test/announce", "", []tfile{{[]string{"some.film.mkv"}, 700 * mb}})
	if _, err := c.OpenTorrent(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if w := eng.wanted[h]; w == nil || len(w) != 0 {
		t.Fatalf("fichiers voulus = %#v, want none", w)
	}
	prev := waitSearch(t, c, h)
	if prev.Film != nil || prev.Note != "Film non reconnu : colle son lien Letterboxd" {
		t.Fatalf("preview = %+v", prev)
	}
	if hits := w.hitList(); len(hits) != 0 {
		t.Fatalf("aucune requête attendue sans titre ni année: %v", hits)
	}
}

func TestOpenTorrentRecognizesArchiveOrg(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	w := newWeb(t, c)
	w.set("archive.test/metadata/fanny-and-alexander-1982_202511",
		`{"metadata":{"title":"Fanny och Alexander","date":"1982-12-17","external-identifier":"urn:imdb:tt0083922"}}`)
	w.set("letterboxd.com/imdb/tt0083922/", letterboxdPage("Fanny and Alexander", 1982, "tt0083922"))
	c.metaWait = 200 * time.Millisecond // the metadata files never come
	p, h := fannyTorrent(t)

	if _, err := c.OpenTorrent(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	prev := waitSearch(t, c, h)
	want := &APIFilm{Title: "Fanny and Alexander", Year: 1982, IMDbID: "tt0083922",
		Cover: "https://a.ltrbxd.com/resized/film-poster/tt0083922.jpg", Torrents: []APITorrent{}}
	if !reflect.DeepEqual(prev.Film, want) {
		t.Fatalf("film = %+v (hits %v)", prev.Film, w.hitList())
	}
	if prev.Note != "Film reconnu grâce à archive.org" {
		t.Fatalf("note = %q", prev.Note)
	}
	c.CancelTorrent(prev.Hash)
}

func TestPreviewUpdatesFromNfo(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	c.metaPollEvery = 5 * time.Millisecond
	w := newWeb(t, c)
	w.set("letterboxd.com/imdb/tt0071853/", letterboxdPage("Monty Python and the Holy Grail", 1975, "tt0071853"))
	n := "Some.Release.Group.Pack"
	p, h := writeTorrent(t, n, "http://tracker.test/announce", "", []tfile{
		{[]string{"movie.mkv"}, 900 * mb},
		{[]string{"info.nfo"}, 512},
	})

	prev, err := c.OpenTorrent(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if !prev.Searching || prev.Film != nil {
		t.Fatalf("preview avant le .nfo = %+v", prev)
	}

	// The engine got the .nfo: on disk and complete.
	nfo := filepath.Join(downloadsDir(""), n, "info.nfo")
	os.MkdirAll(filepath.Dir(nfo), 0o755)
	os.WriteFile(nfo, []byte("IMDb: https://www.imdb.com/title/tt0071853/\n"), 0o644)
	eng.mu.Lock()
	eng.files = map[string][]engine.File{h: {
		{Index: 0, Path: "movie.mkv", Size: 900 * mb},
		{Index: 1, Path: "info.nfo", Size: 512, Done: 512},
	}}
	eng.mu.Unlock()

	prev = waitSearch(t, c, h)
	if prev.Film == nil || prev.Film.IMDbID != "tt0071853" || prev.Film.Title != "Monty Python and the Holy Grail" {
		t.Fatalf("film = %+v (hits %v)", prev.Film, w.hitList())
	}
	if prev.Note != "Film reconnu grâce au fichier info.nfo" {
		t.Fatalf("note = %q", prev.Note)
	}
	c.CancelTorrent(h)
}

func TestPreviewStopsSearchingAfterTimeout(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	c.metaWait, c.metaPollEvery = 30*time.Millisecond, 5*time.Millisecond
	newWeb(t, c)
	p, h := fannyTorrent(t)
	if _, err := c.OpenTorrent(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if prev := waitSearch(t, c, h); prev.Note != "Film non reconnu : colle son lien Letterboxd" {
		t.Fatalf("note = %q", prev.Note)
	}
	c.CancelTorrent(h)
}

func TestStartTorrentWantsVideosAndQueues(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	w := newWeb(t, c)
	w.set("archive.test/metadata/fanny-and-alexander-1982_202511",
		`{"metadata":{"title":"Fanny och Alexander","date":"1982-12-17","external-identifier":"urn:imdb:tt0083922"}}`)
	w.set("letterboxd.com/imdb/tt0083922/", letterboxdPage("Fanny and Alexander", 1982, "tt0083922"))
	p, h := fannyTorrent(t)
	if _, err := c.OpenTorrent(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	waitFilm(t, c, h)
	jobs.SetPaused(true)
	out := filepath.Join(t.TempDir(), "films")

	j, err := c.StartTorrent(h, out, "")
	if err != nil {
		t.Fatal(err)
	}
	if j.Hash != h || j.Name != "Fanny and Alexander (1982)" || j.State != "pending" {
		t.Fatalf("job = %+v", j)
	}
	if w := eng.wanted[h]; !reflect.DeepEqual(w, []int{0, 1}) {
		t.Fatalf("fichiers voulus = %v, want the videos [0 1]", w)
	}
	if len(eng.started) == 0 || eng.started[len(eng.started)-1] != h {
		t.Fatalf("torrent non relancé: %v", eng.started)
	}
	if jobs.Paused() {
		t.Fatal("pause générale non levée")
	}
	got := jobOf(h)
	want := jobs.Job{Hash: h, Title: "Fanny and Alexander", Year: 1982, IMDbID: "tt0083922", OutDir: out,
		DownloadDir: downloadsDir(""), InEngine: true, Size: (1188 + 886) * mb, State: jobs.Pending,
		Videos: []string{"Fanny Episode 1.mp4", "Fanny Episode 2.mp4"}, Wanted: []int{0, 1}}
	got.Added, got.Updated, got.Source = time.Time{}, time.Time{}, ""
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("job = %+v\nwant %+v", got, want)
	}
	if len(eng.added) != 1 {
		t.Fatalf("même disque: pas de nouvel ajout, got %+v", eng.added)
	}
	if _, err := os.Stat(filepath.Join(torrentsDir(), h+".torrent")); !os.IsNotExist(err) {
		t.Fatal("le .torrent gardé doit partir: le moteur l'a")
	}
	if _, err := c.TorrentPreview(h); err == nil {
		t.Fatal("la session doit être oubliée")
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("le .torrent ouvert doit être supprimé une fois le téléchargement lancé")
	}
	// Now a download like any other.
	if st, _ := c.Status(); len(st.Downloads) != 1 || st.Downloads[0].Job == nil {
		t.Fatalf("status = %+v", st.Downloads)
	}
}

func TestStartTorrentWithoutFilm(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	newWeb(t, c)
	p, h := writeTorrent(t, "Mystery_Footage", "http://tracker.test/announce", "", []tfile{{[]string{"clip.mp4"}, 300 * mb}})
	if _, err := c.OpenTorrent(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	j, err := c.StartTorrent(h, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if j.Name != "Mystery Footage" {
		t.Fatalf("nom = %q, want the cleaned torrent name", j.Name)
	}
	got := jobOf(h)
	if got.OutDir != c.FilmsDir() || len(got.Videos) != 0 || got.IMDbID != "" {
		t.Fatalf("job = %+v", got)
	}

	// With a Letterboxd link: that film.
	p2, h2 := writeTorrent(t, "Another_Thing", "http://tracker.test/announce", "", []tfile{{[]string{"a.mkv"}, 300 * mb}})
	w := newWeb(t, c)
	w.set("letterboxd.com/film/faces/", letterboxdPage("Faces", 1968, "tt0062952"))
	if _, err := c.OpenTorrent(context.Background(), p2); err != nil {
		t.Fatal(err)
	}
	if j, err = c.StartTorrent(h2, "", "https://letterboxd.com/film/faces/"); err != nil {
		t.Fatal(err)
	}
	if g := jobOf(h2); g.Title != "Faces" || g.Year != 1968 || g.IMDbID != "tt0062952" {
		t.Fatalf("job = %+v", g)
	}
}

func TestStartTorrentOtherDiskReAdds(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	newWeb(t, c)
	old := sameDisk
	sameDisk = func(a, b string) bool { return false }
	t.Cleanup(func() { sameDisk = old })
	p, h := fannyTorrent(t)
	if _, err := c.OpenTorrent(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "externe")
	if _, err := c.StartTorrent(h, out, ""); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(out, ".todown-downloads")
	if len(eng.removed) != 1 || eng.removed[0] != (removeCall{h, true}) {
		t.Fatalf("retraits = %+v", eng.removed)
	}
	if len(eng.added) != 2 || eng.added[1].dir != other {
		t.Fatalf("ajouts = %+v", eng.added)
	}
	if w := eng.wanted[h]; !reflect.DeepEqual(w, []int{0, 1}) {
		t.Fatalf("fichiers voulus = %v", w)
	}
	if j := jobOf(h); j.DownloadDir != other {
		t.Fatalf("DownloadDir = %q", j.DownloadDir)
	}
}

func TestStartTorrentNeedsRoom(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	newWeb(t, c)
	c.minFree = 1 << 62
	p, h := fannyTorrent(t)
	if _, err := c.OpenTorrent(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if _, err := c.StartTorrent(h, "", ""); err == nil || !strings.Contains(err.Error(), "pas assez de place") {
		t.Fatalf("err = %v", err)
	}
	if jobOf(h).Hash != "" {
		t.Fatal("aucun job sans place")
	}
	if _, err := c.TorrentPreview(h); err != nil {
		t.Fatal("la session reste ouverte: l'utilisateur peut choisir un autre dossier")
	}
}

func TestCancelTorrentRemovesEverything(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	newWeb(t, c)
	p, h := fannyTorrent(t)
	if _, err := c.OpenTorrent(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if err := c.CancelTorrent(h); err != nil {
		t.Fatal(err)
	}
	if len(eng.removed) != 1 || eng.removed[0] != (removeCall{h, true}) {
		t.Fatalf("retraits = %+v", eng.removed)
	}
	if _, err := os.Stat(filepath.Join(torrentsDir(), h+".torrent")); !os.IsNotExist(err) {
		t.Fatal(".torrent gardé non supprimé")
	}
	if _, err := c.TorrentPreview(h); err == nil {
		t.Fatal("session non oubliée")
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal("Annuler garde le .torrent de l'utilisateur")
	}
	if l, _ := jobs.List(); len(l) != 0 {
		t.Fatalf("jobs = %+v", l)
	}
	if err := c.CancelTorrent(h); err != nil {
		t.Fatalf("second Annuler: %v", err)
	}
}

func TestDropStaleAnalyses(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	newWeb(t, c)
	p, h := fannyTorrent(t)
	if _, err := c.OpenTorrent(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	// A new host: the session is gone, the torrent is still in the engine.
	c2, _, _ := newTest(t, eng)
	jobs.Add(jobs.Job{Hash: "queued", Source: filepath.Join(torrentsDir(), "queued.torrent")})
	saveTorrent("queued", []byte("x"))
	if n := c2.DropStaleAnalyses(); n != 1 {
		t.Fatalf("DropStaleAnalyses = %d", n)
	}
	if _, err := eng.Get(h); err == nil {
		t.Fatal("torrent d'analyse resté dans le moteur")
	}
	if _, err := os.Stat(filepath.Join(torrentsDir(), "queued.torrent")); err != nil {
		t.Fatal("le .torrent d'un film en file doit rester")
	}
}

func TestOpenTorrentWithoutVideo(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	p, _ := writeTorrent(t, "Docs", "", "", []tfile{{[]string{"a.pdf"}, mb}})
	if _, err := c.OpenTorrent(context.Background(), p); err == nil {
		t.Fatal("un torrent sans vidéo doit être refusé")
	}
	if len(eng.added) != 0 {
		t.Fatalf("ajouts = %+v", eng.added)
	}
}

// The add window never waits for the network: archive.org, Letterboxd and
// YTS are asked in the background.
func TestOpenTorrentDoesNotWaitForNetwork(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	c.metaWait = 2 * time.Second
	w := newWeb(t, c)
	archive := "archive.test/metadata/fanny-and-alexander-1982_202511"
	w.set(archive, `{"metadata":{"title":"Fanny och Alexander","date":"1982-12-17","external-identifier":"urn:imdb:tt0083922"}}`)
	w.set("letterboxd.com/imdb/tt0083922/", letterboxdPage("Fanny and Alexander", 1982, "tt0083922"))
	release := w.hold(archive)
	defer release()
	p, h := fannyTorrent(t)

	done := make(chan APITorrentPreview, 1)
	go func() {
		prev, err := c.OpenTorrent(context.Background(), p)
		if err != nil {
			t.Error(err)
		}
		done <- prev
	}()
	var prev APITorrentPreview
	select {
	case prev = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("OpenTorrent attend archive.org")
	}
	if !prev.Searching || prev.Film != nil || prev.Name != "fanny-and-alexander-1982_202511" {
		t.Fatalf("aperçu immédiat = %+v", prev)
	}

	release()
	deadline := time.Now().Add(5 * time.Second)
	for prev.Film == nil {
		if time.Now().After(deadline) {
			t.Fatalf("film jamais trouvé (hits %v)", w.hitList())
		}
		time.Sleep(5 * time.Millisecond)
		prev, _ = c.TorrentPreview(h)
	}
	if prev.Film.IMDbID != "tt0083922" || prev.Note != "Film reconnu grâce à archive.org" {
		t.Fatalf("aperçu = %+v", prev)
	}
	c.CancelTorrent(h)
}

// Two « Télécharger » at once: one job, the other call refused.
func TestStartTorrentOnlyOnce(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	w := newWeb(t, c)
	w.set("letterboxd.com/film/faces/", letterboxdPage("Faces", 1968, "tt0062952"))
	release := w.hold("letterboxd.com/film/faces/")
	defer release()
	p, h := writeTorrent(t, "Another_Thing", "http://tracker.test/announce", "", []tfile{{[]string{"a.mkv"}, 300 * mb}})
	if _, err := c.OpenTorrent(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := c.StartTorrent(h, "", "https://letterboxd.com/film/faces/")
			errs <- err
		}()
	}
	// One call waits on Letterboxd, the other is refused at once.
	select {
	case err := <-errs:
		if err == nil || err.Error() != "téléchargement déjà en cours de lancement" {
			t.Fatalf("second appel: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("le second appel n'est pas refusé")
	}
	release()
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if l, _ := jobs.List(); len(l) != 1 {
		t.Fatalf("jobs = %+v", l)
	}
}

// A failed « Télécharger » can be tried again.
func TestStartTorrentRetryAfterFailure(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	newWeb(t, c)
	p, h := writeTorrent(t, "Another_Thing", "http://tracker.test/announce", "", []tfile{{[]string{"a.mkv"}, 300 * mb}})
	if _, err := c.OpenTorrent(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if _, err := c.StartTorrent(h, "", "https://letterboxd.com/film/inconnu/"); err == nil {
		t.Fatal("lien Letterboxd introuvable: erreur attendue")
	}
	if _, err := c.StartTorrent(h, "", ""); err != nil {
		t.Fatalf("second essai: %v", err)
	}
}
