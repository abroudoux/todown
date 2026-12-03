package core

import (
	"context"
	"crypto/sha1"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"github.com/abroudoux/todown/internal/engine"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/lists"
)

// testMetainfo builds a small valid .torrent.
func testMetainfo(t *testing.T, name string) []byte {
	t.Helper()
	info := metainfo.Info{Name: name, PieceLength: 16 << 10, Length: 10}
	h := sha1.Sum(make([]byte, 10))
	info.Pieces = h[:]
	ib, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	data, err := bencode.Marshal(metainfo.MetaInfo{InfoBytes: ib})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

const filmPage = `<html><meta property="og:title" content="Faces (1968)">
<a href="https://www.imdb.com/title/tt0062952/">IMDb</a></html>`

func ytsAnswer(torrentURL string) string {
	return `{"status":"ok","data":{"movie_count":1,"movies":[{"id":1,"imdb_code":"tt0062952","title":"Faces","title_long":"Faces (1968)","year":1968,
"torrents":[{"url":"` + torrentURL + `","hash":"ABCDEF0123456789ABCDEF0123456789ABCDEF01","quality":"720p","type":"bluray","size":"1 GB","size_bytes":1000},
{"url":"` + torrentURL + `","hash":"1111111111111111111111111111111111111111","quality":"1080p","type":"bluray","size":"2 GB","size_bytes":2000}]}]}}`
}

// fakeWeb answers Letterboxd and YTS; torrent is the .torrent body (nil: 404).
func fakeWeb(torrent []byte) *http.Client {
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.URL.Host == "letterboxd.com" && strings.HasPrefix(r.URL.Path, "/film/"):
			return reply(200, filmPage), nil
		case strings.HasSuffix(r.URL.Path, "list_movies.json"):
			return reply(200, ytsAnswer("https://yts.example/torrent/download/x")), nil
		case r.URL.Host == "yts.example" && torrent != nil:
			return reply(200, string(torrent)), nil
		}
		return reply(404, "not found"), nil
	})}
}

func TestResolveDefaultsToBestQuality(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, nil)
	c.HTTP = fakeWeb(nil)
	r, err := c.Resolve("https://letterboxd.com/film/faces/")
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != "film" || r.Film.Title != "Faces" || r.Film.IMDbID != "tt0062952" || len(r.Film.Torrents) != 2 {
		t.Fatalf("resolved = %+v", r.Film)
	}
	if r.Film.Default != "1111111111111111111111111111111111111111" {
		t.Fatalf("défaut = %q, attendu le 1080p", r.Film.Default)
	}
}

func TestAddFallsBackToMagnet(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, _, _ := newTest(t, fe)
	c.HTTP = fakeWeb(nil) // the .torrent is blocked
	j, err := c.Add("https://letterboxd.com/film/faces/", "ABCDEF0123456789ABCDEF0123456789ABCDEF01")
	if err != nil {
		t.Fatal(err)
	}
	h := "abcdef0123456789abcdef0123456789abcdef01"
	if j.Hash != h || j.State != "pending" || j.Name != "Faces (1968)" {
		t.Fatalf("job = %+v", j)
	}
	dl := downloadsDir(c.filmsDir())
	if len(fe.added) != 1 || fe.added[0].kind != "magnet" || fe.added[0].dir != dl ||
		!strings.HasPrefix(fe.added[0].src, "magnet:?xt=urn:btih:ABCDEF") {
		t.Fatalf("ajouts = %+v", fe.added)
	}
	if fe.limits[h] != 20 {
		t.Fatalf("envoi non limité: %v", fe.limits)
	}
	got := job(t, h)
	if got.Source != fe.added[0].src || got.DownloadDir != dl || got.OutDir != c.filmsDir() || got.IMDbID != "tt0062952" {
		t.Fatalf("job enregistré = %+v", got)
	}
}

func TestAddSavesTorrentForTheHost(t *testing.T) {
	isolate(t)
	data := testMetainfo(t, "Faces.mkv")
	h, _ := infoHash(data)
	c, _, _ := newTest(t, nil) // not the host: the job is only queued
	c.HTTP = fakeWeb(data)
	out := filepath.Join(t.TempDir(), "ailleurs")
	j, err := c.AddTo("https://letterboxd.com/film/faces/", "ABCDEF0123456789ABCDEF0123456789ABCDEF01", out)
	if err != nil {
		t.Fatal(err)
	}
	if j.Hash != h {
		t.Fatalf("hash = %q, attendu celui du .torrent %q", j.Hash, h)
	}
	got := job(t, h)
	if got.Source != filepath.Join(torrentsDir(), h+".torrent") || got.OutDir != out {
		t.Fatalf("job = %+v", got)
	}
	if b, err := os.ReadFile(got.Source); err != nil || string(b) != string(data) {
		t.Fatalf(".torrent non enregistré: %v", err)
	}

	// The host picks it up from the saved file.
	fe := newFakeEngine()
	host, _, _ := newTest(t, fe)
	host.step(context.Background())
	if len(fe.added) != 1 || fe.added[0].kind != "metainfo" || fe.added[0].src != string(data) || fe.added[0].dir != got.DownloadDir {
		t.Fatalf("ajouts de l'hôte = %+v", fe.added)
	}
}

func TestAddUnknownTorrent(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	c.HTTP = fakeWeb(nil)
	if _, err := c.Add("https://letterboxd.com/film/faces/", "ffff"); err == nil || !strings.Contains(err.Error(), "introuvable") {
		t.Fatalf("err = %v", err)
	}
}

func TestDeleteManyNeverTouchesFinishedFilm(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, _, _ := newTest(t, fe)
	films := t.TempDir()
	mkv := filepath.Join(films, "(1968) Faces - 2h10.mkv")
	os.WriteFile(mkv, []byte("film"), 0o644)

	fe.put(engine.Torrent{Hash: "dl", Name: "Husbands", Path: "/raw/Husbands", State: engine.Downloading})
	fe.put(engine.Torrent{Hash: "done", Name: "Faces", Path: "/raw/Faces", State: engine.Done})
	jobs.Add(jobs.Job{Hash: "dl", Title: "Husbands", Year: 1970})
	jobs.Add(jobs.Job{Hash: "done", Title: "Faces", Year: 1968})
	jobs.Set("done", jobs.Done, mkv)
	jobs.Add(jobs.Job{Hash: "gone", Title: "Tootsie", Year: 1982}) // finished, torrent already dropped
	jobs.Set("gone", jobs.Done, filepath.Join(films, "tootsie.mkv"))
	jobs.Add(jobs.Job{Hash: "conv", Title: "Opening Night", Year: 1977})
	jobs.Set("conv", jobs.Running, "")

	r := c.Delete("DL", "done", "gone", "conv")
	if r.Deleted != 3 || len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "Opening Night (1977)") ||
		!strings.Contains(r.Errors[0], "conversion en cours") {
		t.Fatalf("résultat = %+v", r)
	}
	want := map[removeCall]bool{{"dl", true}: true, {"done", true}: true}
	if len(fe.removed) != 2 || !want[fe.removed[0]] || !want[fe.removed[1]] {
		t.Fatalf("retraits = %+v", fe.removed)
	}
	if b, err := os.ReadFile(mkv); err != nil || string(b) != "film" {
		t.Fatal("le .mkv final a été touché")
	}
	if hasJob(t, "dl") || hasJob(t, "done") || hasJob(t, "gone") || !hasJob(t, "conv") {
		t.Fatal("mauvais films retirés de la liste")
	}
}

func TestDeleteKeepsMkvInsideTorrentFolder(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, _, _ := newTest(t, fe)
	raw := t.TempDir()
	mkv := filepath.Join(raw, "Faces.mkv")
	fe.put(engine.Torrent{Hash: "done", Name: "x", Path: raw, State: engine.Done})
	jobs.Add(jobs.Job{Hash: "done", Title: "Faces"})
	jobs.Set("done", jobs.Done, mkv)
	if r := c.Delete("done"); r.Deleted != 1 {
		t.Fatalf("résultat = %+v", r)
	}
	if len(fe.removed) != 1 || fe.removed[0].data {
		t.Fatalf("les fichiers du torrent contiennent le film: ils doivent rester (%+v)", fe.removed)
	}
}

func TestDeleteWithoutEngineIsDoneByTheHost(t *testing.T) {
	isolate(t)
	client, _, _ := newTest(t, nil)
	jobs.Add(jobs.Job{Hash: "dl", Title: "Husbands", Year: 1970})
	if r := client.Delete("dl"); r.Deleted != 1 || len(r.Errors) != 0 {
		t.Fatalf("résultat = %+v", r)
	}
	s, _ := client.Status()
	if len(s.Downloads) != 0 {
		t.Fatalf("un film retiré ne doit plus s'afficher: %+v", s.Downloads)
	}

	fe := newFakeEngine()
	fe.put(engine.Torrent{Hash: "dl", Name: "Husbands", State: engine.Downloading})
	host, _, _ := newTest(t, fe)
	host.step(context.Background())
	if len(fe.removed) != 1 || fe.removed[0] != (removeCall{"dl", true}) || hasJob(t, "dl") {
		t.Fatalf("retrait non fait par l'hôte: %+v", fe.removed)
	}
}

func TestRemoveMissing(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, nil)
	u := "https://letterboxd.com/u/list/l/"
	lists.Update(func(s *lists.Store) error {
		s.Missing = []lists.Missing{{Slug: "a", Name: "A", URL: u}, {Slug: "b", Name: "B", URL: u}, {Slug: "a", Name: "A", URL: "https://letterboxd.com/u/list/m/"}}
		return nil
	})
	if err := c.RemoveMissing(u + "/a"); err != nil {
		t.Fatal(err)
	}
	m, err := c.Missing()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Missing) != 2 {
		t.Fatalf("restants = %+v", m.Missing)
	}
	for _, x := range m.Missing {
		if x.URL == u && x.Slug == "a" {
			t.Fatal("film non retiré")
		}
	}
}

func TestPauseAllThenStatusOffersResume(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, _, _ := newTest(t, fe)
	fe.put(engine.Torrent{Hash: "dl", Name: "Husbands", State: engine.Downloading, Added: time.Now()})
	fe.put(engine.Torrent{Hash: "done", Name: "Faces", State: engine.Done, Progress: 1, Added: time.Now()})
	s, _ := c.Status()
	if s.AllAction != "pause" {
		t.Fatalf("all_action = %q", s.AllAction)
	}
	if err := c.PauseAll(true); err != nil {
		t.Fatal(err)
	}
	if len(fe.stopped) != 1 || fe.stopped[0] != "dl" {
		t.Fatalf("arrêtés = %v", fe.stopped)
	}
	s, _ = c.Status()
	if !s.Paused || s.AllAction != "resume" {
		t.Fatalf("status = paused %v, all_action %q", s.Paused, s.AllAction)
	}
	c.PauseAll(false)
	if s, _ = c.Status(); s.Paused || s.AllAction != "pause" {
		t.Fatalf("status = paused %v, all_action %q", s.Paused, s.AllAction)
	}
}

func TestPauseAllWithoutEngineIsAppliedByHost(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	fe.put(engine.Torrent{Hash: "dl", State: engine.Downloading})
	host, _, _ := newTest(t, fe)
	host.step(context.Background())

	client, _, _ := newTest(t, nil)
	if err := client.PauseAll(true); err != nil {
		t.Fatal(err)
	}
	host.step(context.Background())
	if len(fe.stopped) != 1 {
		t.Fatalf("pause non appliquée par l'hôte: %v", fe.stopped)
	}
	client.PauseAll(false)
	host.step(context.Background())
	if len(fe.started) != 1 {
		t.Fatalf("reprise non appliquée par l'hôte: %v", fe.started)
	}
}

func TestStatusMergesEngineAndJobs(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, _, _ := newTest(t, fe)
	fe.put(engine.Torrent{Hash: "dl", Name: "Husbands.1970.1080p", State: engine.Downloading, Progress: 0.5, Down: 100, Up: 2, Added: time.Now()})
	jobs.Add(jobs.Job{Hash: "dl", Title: "Husbands", Year: 1970})
	jobs.Add(jobs.Job{Hash: "done", Title: "Faces", Year: 1968})
	jobs.Set("done", jobs.Done, "/films/Faces.mkv")
	s, err := c.Status()
	if err != nil {
		t.Fatal(err)
	}
	if !s.Transmission || s.Down != 100 || s.Up != 2 || len(s.Downloads) != 2 || s.Engine != "embedded" {
		t.Fatalf("status = %+v", s)
	}
	d := s.Downloads[0]
	if d.Hash != "dl" || d.Name != "Husbands (1970)" || d.State != "downloading" || d.Job.State != "pending" {
		t.Fatalf("ligne 1 = %+v", d)
	}
	d = s.Downloads[1]
	if d.Hash != "done" || d.State != "removed" || d.Progress != 1 || d.Job.Output != "/films/Faces.mkv" {
		t.Fatalf("ligne 2 = %+v", d)
	}
}

func TestImportListSkipsPresentFilms(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, _, _ := newTest(t, fe)
	parent := t.TempDir()
	listPage := `<meta property="og:title" content="Cassavetes">
<div data-target-link="/film/faces/" data-item-name="Faces (1968)"></div>
<div data-target-link="/film/husbands/" data-item-name="Husbands (1970)"></div>
<div data-target-link="/film/nope/" data-item-name="Nope (2022)"></div>`
	c.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.URL.Path == "/u/list/cassavetes/":
			return reply(200, listPage), nil
		case r.URL.Path == "/film/faces/":
			return reply(200, filmPage), nil
		case r.URL.Path == "/film/husbands/":
			return reply(200, `<meta property="og:title" content="Husbands (1970)">`), nil
		case r.URL.Path == "/film/nope/":
			return reply(200, `<meta property="og:title" content="Nope (2022)">`), nil
		case strings.HasSuffix(r.URL.Path, "list_movies.json"):
			if q := r.URL.Query().Get("query_term"); q == "Nope" {
				return reply(200, `{"status":"ok","data":{"movies":[]}}`), nil
			}
			if q := r.URL.Query().Get("query_term"); q == "Husbands" {
				return reply(200, `{"status":"ok","data":{"movies":[{"title":"Husbands","year":1970,"torrents":[{"hash":"2222222222222222222222222222222222222222","quality":"1080p","size_bytes":1000}]}]}}`), nil
			}
			return reply(200, ytsAnswer("https://yts.example/x")), nil
		}
		return reply(404, ""), nil
	})}
	// Faces is already there, in the current flat layout.
	dir := filepath.Join(parent, "Cassavetes")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "(1968) Faces - 2h10.mkv"), nil, 0o644)

	r, err := c.ImportList(context.Background(), "https://letterboxd.com/u/list/cassavetes/", parent, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Started != 1 || r.Present != 1 || r.Missing != 1 || r.Dir != dir {
		t.Fatalf("rapport = %+v", r)
	}
	if len(fe.added) != 1 || fe.added[0].dir != downloadsDir(parent) {
		t.Fatalf("ajouts = %+v", fe.added)
	}
	j := job(t, "2222222222222222222222222222222222222222")
	if j.OutDir != dir || j.Source == "" {
		t.Fatalf("job = %+v", j)
	}
	s, _ := lists.Load()
	if s.Parents["https://letterboxd.com/u/list/cassavetes/"] != parent || len(s.Missing) != 1 || s.Missing[0].Reason != "pas sur YTS" {
		t.Fatalf("store = %+v", s)
	}
}

func TestDownloadsDirFollowsDestinationDisk(t *testing.T) {
	isolate(t)
	if got := downloadsDir(""); !strings.HasSuffix(got, "downloads") {
		t.Fatalf("downloadsDir = %q", got)
	}
	t.Setenv("TODOWN_DOWNLOAD_DIR", "/ailleurs")
	if got := downloadsDir("/films"); got != "/ailleurs" {
		t.Fatalf("downloadsDir = %q", got)
	}
}

func TestAddEndsGlobalPause(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, _, _ := newTest(t, fe)
	c.HTTP = fakeWeb(testMetainfo(t, "Faces.mkv"))
	fe.torrents["ancien"] = &engine.Torrent{Hash: "ancien", State: engine.Paused}
	jobs.SetPaused(true)
	c.lastPaused.Store(true)
	j, err := c.Add("https://letterboxd.com/film/faces/", "ABCDEF0123456789ABCDEF0123456789ABCDEF01")
	if err != nil {
		t.Fatal(err)
	}
	if len(fe.stopped) != 0 {
		t.Fatalf("film ajouté mis en pause : arrêtés = %v", fe.stopped)
	}
	if jobs.Paused() || c.lastPaused.Load() {
		t.Fatal("la pause générale est restée après un ajout")
	}
	if len(fe.started) != 0 {
		t.Fatalf("les films déjà en pause ont été relancés : %v", fe.started)
	}
	got := job(t, j.Hash)
	if !got.InEngine {
		t.Fatal("job non marqué InEngine")
	}
	if _, err := os.Stat(got.Source); !os.IsNotExist(err) {
		t.Fatal(".torrent gardé alors que le moteur l'a")
	}
}

func TestForgetUnfinishedRemovesItsTorrent(t *testing.T) {
	isolate(t)
	client, _, _ := newTest(t, nil)
	jobs.Add(jobs.Job{Hash: "dl", Title: "Husbands"})
	if err := client.Forget("dl"); err != nil {
		t.Fatal(err)
	}
	if j := job(t, "dl"); j.State != jobs.Removing {
		t.Fatalf("sans moteur, le retrait doit passer par l'hôte: %+v", j)
	}

	fe := newFakeEngine()
	host, _, _ := newTest(t, fe)
	fe.put(engine.Torrent{Hash: "dl2", State: engine.Downloading})
	jobs.Add(jobs.Job{Hash: "dl2", Title: "Faces"})
	if err := host.Forget("dl2"); err != nil {
		t.Fatal(err)
	}
	if hasJob(t, "dl2") || len(fe.removed) != 1 {
		t.Fatalf("torrent laissé orphelin: %+v", fe.removed)
	}

	fe.put(engine.Torrent{Hash: "done", State: engine.Done})
	jobs.Add(jobs.Job{Hash: "done", Title: "Tootsie"})
	jobs.Set("done", jobs.Done, "/films/t.mkv")
	host.Forget("done")
	if hasJob(t, "done") || len(fe.removed) != 1 {
		t.Fatalf("un film terminé est seulement oublié: %+v", fe.removed)
	}

	jobs.Add(jobs.Job{Hash: "conv", Title: "Opening Night"})
	jobs.Set("conv", jobs.Running, "")
	if err := host.Forget("conv"); err == nil || !strings.Contains(err.Error(), "conversion en cours") {
		t.Fatalf("err = %v", err)
	}
}

func TestCleanDropsFinishedAndSavedTorrents(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, nil)
	saved, _ := saveTorrent("bbbb", []byte("d4:infoe"))
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "A"})
	jobs.Set("aaaa", jobs.Done, "/x.mkv")
	jobs.Add(jobs.Job{Hash: "bbbb", Title: "B", Source: saved})
	jobs.Set("bbbb", jobs.Failed, "boom")
	jobs.Add(jobs.Job{Hash: "cccc", Title: "C"})
	n, err := c.Clean()
	if err != nil || n != 2 || hasJob(t, "aaaa") || hasJob(t, "bbbb") || !hasJob(t, "cccc") {
		t.Fatalf("Clean = %d, %v", n, err)
	}
	if _, err := os.Stat(saved); !os.IsNotExist(err) {
		t.Fatal(".torrent d'un film en échec gardé après clean")
	}
}

// Films unticked in the list sheet are left out, now and when the list is
// imported again (retry), until an import picks them again.
func TestImportListLeavesOutSkippedFilms(t *testing.T) {
	isolate(t)
	fe := newFakeEngine()
	c, _, _ := newTest(t, fe)
	parent := t.TempDir()
	const u = "https://letterboxd.com/u/list/cassavetes/"
	listPage := `<meta property="og:title" content="Cassavetes">
<div data-target-link="/film/faces/" data-item-name="Faces (1968)"></div>
<div data-target-link="/film/husbands/" data-item-name="Husbands (1970)"></div>`
	var looked []string
	c.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.URL.Path == "/u/list/cassavetes/":
			return reply(200, listPage), nil
		case r.URL.Path == "/film/faces/":
			looked = append(looked, "faces")
			return reply(200, filmPage), nil
		case r.URL.Path == "/film/husbands/":
			looked = append(looked, "husbands")
			return reply(200, `<meta property="og:title" content="Husbands (1970)">`), nil
		case strings.HasSuffix(r.URL.Path, "list_movies.json"):
			if r.URL.Query().Get("query_term") == "Husbands" {
				return reply(200, `{"status":"ok","data":{"movies":[{"title":"Husbands","year":1970,"torrents":[{"hash":"2222222222222222222222222222222222222222","quality":"1080p","size_bytes":1000}]}]}}`), nil
			}
			return reply(200, ytsAnswer("https://yts.example/x")), nil
		}
		return reply(404, ""), nil
	})}

	r, err := c.ImportList(context.Background(), u, parent, []string{"husbands"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Started != 1 || r.Present != 0 || r.Missing != 0 || !reflect.DeepEqual(looked, []string{"faces"}) {
		t.Fatalf("rapport = %+v, films lus = %v", r, looked)
	}

	res, err := c.Resolve(u)
	if err != nil {
		t.Fatal(err)
	}
	want := []APIListFilm{{Slug: "faces", Name: "Faces (1968)"}, {Slug: "husbands", Name: "Husbands (1970)", Skipped: true}}
	if !reflect.DeepEqual(res.List.Films, want) {
		t.Fatalf("films = %+v", res.List.Films)
	}

	// A retry (skip nil) leaves Husbands out again.
	looked = nil
	if _, err := c.ImportList(context.Background(), u, "", nil); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(looked, []string{"faces"}) {
		t.Fatalf("films lus = %v", looked)
	}

	// Nothing left to download.
	if _, err := c.ImportList(context.Background(), u, "", []string{"faces", "husbands"}); err == nil {
		t.Fatal("une liste sans film choisi est importée")
	}

	// Picking every film again forgets the films left out.
	if _, err := c.ImportList(context.Background(), u, "", []string{}); err != nil {
		t.Fatal(err)
	}
	if s, _ := lists.Load(); len(s.Skipped) != 0 {
		t.Fatalf("laissés de côté = %v", s.Skipped)
	}
}
