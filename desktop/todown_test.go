package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/abroudoux/todown/internal/client"
	"github.com/abroudoux/todown/internal/core"
	"github.com/abroudoux/todown/internal/lists"
)

// fakeCore is the host's main API, in memory: a small core.
type fakeCore struct {
	mu        sync.Mutex
	status    core.APIStatus
	missing   core.APIMissingReport
	resolved  map[string]core.APIResolved
	added     []string // link|hash
	imported  []string // link|parent
	paused    map[string]bool
	deleted   []string
	removedM  []string
	addedM    []string // id|hash (AddMissing)
	deleteErr []string
	restarts  int
	torrents  map[string]core.APITorrentPreview
	opened    []string // paths of the .torrent files opened
	started   []string // hash|outDir|letterboxd
	cancelled []string
}

func (f *fakeCore) OpenTorrent(_ context.Context, path string) (core.APITorrentPreview, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened = append(f.opened, path)
	for _, p := range f.torrents {
		return p, nil
	}
	return core.APITorrentPreview{}, errors.New("pas un .torrent")
}

func (f *fakeCore) TorrentPreview(_ context.Context, hash string) (core.APITorrentPreview, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.torrents[hash]
	if !ok {
		return p, errors.New("torrent inconnu")
	}
	return p, nil
}

func (f *fakeCore) StartTorrent(_ context.Context, hash, outDir, letterboxd string) (core.APIJob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, hash+"|"+outDir+"|"+letterboxd)
	return core.APIJob{Hash: hash, State: "pending"}, nil
}

func (f *fakeCore) CancelTorrent(_ context.Context, hash string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelled = append(f.cancelled, hash)
	return nil
}

// Restart is the host restarting: it then runs the configured engine.
func (f *fakeCore) Restart(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restarts++
	f.status.Engine = f.status.EngineConfigured
	return nil
}

func newFakeCore() *fakeCore {
	return &fakeCore{
		status: core.APIStatus{
			Transmission: true, Engine: "embedded", EngineConfigured: "embedded", OutDir: "/films",
			Downloads: []core.APIDownload{
				{Hash: "dl", Name: "Husbands (1970)", State: "downloading", Progress: 0.5, Size: 2_000_000_000, Left: 1_000_000_000, Down: 1_500_000, Peers: 9, Seeders: 4, ETA: 3700, Job: &core.APIJobInfo{State: "pending"}},
				{Hash: "done", Name: "Faces (1968)", State: "finished", Progress: 1, Size: 1_230_000_000, Job: &core.APIJobInfo{State: "done", Output: "/films/Faces (1968).mkv"}},
			},
			CanPauseAll: true, AllAction: "pause",
		},
		missing:  core.APIMissingReport{Missing: []lists.Missing{}},
		resolved: map[string]core.APIResolved{},
		paused:   map[string]bool{},
	}
}

func (f *fakeCore) Status(context.Context) (core.APIStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status, nil
}

func (f *fakeCore) Missing(context.Context) (core.APIMissingReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.missing, nil
}

func (f *fakeCore) Resolve(_ context.Context, link string) (core.APIResolved, error) {
	r, ok := f.resolved[link]
	if !ok {
		return r, errors.New("film introuvable sur Letterboxd")
	}
	return r, nil
}

func (f *fakeCore) Add(_ context.Context, link, hash string, _ client.AddOptions) (core.APIJob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.added = append(f.added, link+"|"+hash)
	return core.APIJob{Hash: hash, State: "pending"}, nil
}

func (f *fakeCore) ImportList(_ context.Context, link, parent string, skip []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	entry := link + "|" + parent
	if skip == nil {
		entry += "|as last time"
	} else {
		entry += "|" + strings.Join(skip, ",")
	}
	f.imported = append(f.imported, entry)
	return nil
}

func (f *fakeCore) Pause(_ context.Context, hash string, pause bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paused[hash] = pause
	return nil
}

// PauseAll behaves like core.PauseAll + core.Status: everything unfinished
// pauses and the global button offers to resume.
func (f *fakeCore) PauseAll(_ context.Context, pause bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status.Paused = pause
	for i, d := range f.status.Downloads {
		if d.Progress < 1 {
			if pause {
				f.status.Downloads[i].State = "paused"
			} else {
				f.status.Downloads[i].State = "downloading"
			}
		}
	}
	f.status.CanPauseAll, f.status.CanResumeAll = !pause, pause
	f.status.AllAction = map[bool]string{true: "resume", false: "pause"}[pause]
	return nil
}

func (f *fakeCore) Delete(_ context.Context, hashes ...string) (core.DeleteResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, hashes...)
	return core.DeleteResult{Deleted: len(hashes), Errors: append([]string{}, f.deleteErr...)}, nil
}

func (f *fakeCore) RemoveMissing(_ context.Context, ids ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removedM = append(f.removedM, ids...)
	return nil
}

func (f *fakeCore) AddMissing(_ context.Context, id, hash string) (core.APIJob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.addedM = append(f.addedM, id+"|"+hash)
	return core.APIJob{Hash: hash, State: "pending"}, nil
}

func (f *fakeCore) ClearMissing(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.missing.Missing = nil
	return nil
}

type opened struct{ revealed, opened []string }

func newTodown(f *fakeCore) (*Todown, *opened) {
	o := &opened{}
	return &Todown{
		connect: func(context.Context) (todownHost, error) { return f, nil },
		reveal:  func(p string) error { o.revealed = append(o.revealed, p); return nil },
		open:    func(p string) error { o.opened = append(o.opened, p); return nil },
		exists:  func(p string) bool { return strings.HasPrefix(p, "/films") },
		home:    "/Users/marie",
	}, o
}

// Brief, step 1: PauseAll then Status().AllAction == "resume".
func TestPauseAllThenStatusOffersResume(t *testing.T) {
	ctx := context.Background()
	s, _ := newTodown(newFakeCore())
	v, err := s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v.AllAction != "pause" || v.AllLabel != "Tout mettre en pause" || !v.AllEnabled {
		t.Fatalf("avant: %q %q %v", v.AllAction, v.AllLabel, v.AllEnabled)
	}
	if err := s.PauseAll(ctx); err != nil {
		t.Fatal(err)
	}
	v, _ = s.Status(ctx)
	if v.AllAction != "resume" || v.AllLabel != "Tout reprendre" {
		t.Fatalf("après PauseAll: %q %q", v.AllAction, v.AllLabel)
	}
	if v.Rows[0].Badge != "En pause" || !v.Rows[0].Paused || v.Rows[0].ToggleLabel != "Reprendre" {
		t.Fatalf("ligne en pause: %+v", v.Rows[0])
	}
	if err := s.ResumeAll(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ = s.Status(ctx); v.AllAction != "pause" {
		t.Fatalf("après ResumeAll: %q", v.AllAction)
	}
}

// Brief, step 1: ImportList passes the chosen location on.
func TestImportListPassesLocation(t *testing.T) {
	ctx := context.Background()
	f := newFakeCore()
	s, _ := newTodown(f)
	if err := s.ImportList(ctx, "https://letterboxd.com/u/list/x/", "/Volumes/Externe/Films", []string{"faces"}); err != nil {
		t.Fatal(err)
	}
	// The sheet with every film selected: nothing left out, not « as last time ».
	if err := s.ImportList(ctx, "https://letterboxd.com/u/list/y/", "", nil); err != nil {
		t.Fatal(err)
	}
	// A retry leaves out the films left out last time.
	if err := s.RetryList(ctx, "https://letterboxd.com/u/list/z/"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"https://letterboxd.com/u/list/x/|/Volumes/Externe/Films|faces",
		"https://letterboxd.com/u/list/y/||",
		"https://letterboxd.com/u/list/z/||as last time",
	}
	if !reflect.DeepEqual(f.imported, want) {
		t.Fatalf("importés = %v", f.imported)
	}
}

func TestChooseListLocation(t *testing.T) {
	ctx := context.Background()
	s, _ := newTodown(newFakeCore())
	var asked string
	s.pickDir = func(title, start string) (string, error) { asked = start; return "", nil }
	loc, err := s.ChooseListLocation(ctx, "/Users/marie/films", "Cassavetes")
	if err != nil || loc.Parent != "" || asked != "/Users/marie/films" {
		t.Fatalf("annulé: %+v %v (départ %q)", loc, err, asked)
	}
	s.pickDir = func(string, string) (string, error) { return "/Volumes/Externe", nil }
	loc, _ = s.ChooseListLocation(ctx, "/Users/marie/films", "Cassavetes")
	if loc.Parent != "/Volumes/Externe" || loc.Location != "/Volumes/Externe/Cassavetes" {
		t.Fatalf("choisi: %+v", loc)
	}
}

func TestResolveFilmPreselectsDefault(t *testing.T) {
	ctx := context.Background()
	f := newFakeCore()
	link := "https://letterboxd.com/film/a-child-is-waiting/"
	f.resolved[link] = core.APIResolved{Kind: "film", Film: &core.APIFilm{
		Title: "A Child Is Waiting", Year: 1963, Cover: "https://x/c.jpg", Default: "b",
		Torrents: []core.APITorrent{
			{Hash: "a", Quality: "720p", Type: "bluray", Codec: "x264", Size: "800 MB", Seeds: 3},
			{Hash: "b", Quality: "1080p", Type: "bluray", Codec: "x264", Size: "1.6 GB", Seeds: 12},
			{Hash: "c", Quality: "2160p", Type: "web", Codec: "x265", Size: "4 GB", Seeds: 1},
		},
	}}
	s, _ := newTodown(f)
	p, err := s.Resolve(ctx, "  "+link+"\n")
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != "film" || p.Film == nil || p.Film.Selected != "b" || len(p.Film.Versions) != 3 || p.Link != link {
		t.Fatalf("aperçu: %+v", p)
	}
	if p.Film.Year != "1963" || p.Film.Versions[1].Seeds != "12" || p.Film.Versions[1].Source != "bluray" {
		t.Fatalf("film: %+v", p.Film)
	}
	if err := s.Add(ctx, link, "b"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.added, []string{link + "|b"}) {
		t.Fatalf("ajoutés = %v", f.added)
	}
	// Without a default known among the versions, the last one (the best).
	f.resolved[link].Film.Default = ""
	if p, _ = s.Resolve(ctx, link); p.Film.Selected != "c" {
		t.Fatalf("sans défaut: %q", p.Film.Selected)
	}
}

// A sure Internet Archive version is selected; a proposed one never is, and
// carries its note and page.
func TestResolveArchiveVersions(t *testing.T) {
	ctx := context.Background()
	f := newFakeCore()
	link := "https://letterboxd.com/film/the-kid/"
	note := "Trouvé par le titre sur Internet Archive : vérifie que c'est le bon film"
	f.resolved[link] = core.APIResolved{Kind: "film", Film: &core.APIFilm{
		Title: "The Kid", Year: 1921, Default: "ia:sure",
		Torrents: []core.APITorrent{
			{Hash: "ia:sure", Quality: "480p", Size: "700 MB", Origin: "archive", Page: "https://archive.org/details/sure", Sure: true},
			{Hash: "ia:maybe", Quality: "720p", Size: "1 GB", Origin: "archive", Page: "https://archive.org/details/maybe", Note: note},
		},
	}}
	s, _ := newTodown(f)
	p, err := s.Resolve(ctx, link)
	if err != nil {
		t.Fatal(err)
	}
	if p.Film.Selected != "ia:sure" || len(p.Film.Versions) != 2 {
		t.Fatalf("sûr: %+v", p.Film)
	}
	v := p.Film.Versions[1]
	if v.Source != "Internet Archive" || v.Seeds != "" || v.Codec != "" || !v.Check || v.Note != note || v.Page != "https://archive.org/details/maybe" {
		t.Fatalf("version proposée: %+v", v)
	}
	if p.Film.Versions[0].Source != "Internet Archive" || p.Film.Versions[0].Note != "" || p.Film.Versions[0].Check {
		t.Fatalf("version sûre: %+v", p.Film.Versions[0])
	}
	// Only proposed versions: nothing selected, the user picks one.
	f.resolved[link] = core.APIResolved{Kind: "film", Film: &core.APIFilm{
		Title: "The Kid", Year: 1921,
		Torrents: []core.APITorrent{{Hash: "ia:maybe", Origin: "archive", Note: note}},
	}}
	if p, _ = s.Resolve(ctx, link); p.Film.Selected != "" {
		t.Fatalf("proposée choisie d'avance: %q", p.Film.Selected)
	}
	// YTS and proposed versions without default: the last YTS one.
	f.resolved[link] = core.APIResolved{Kind: "film", Film: &core.APIFilm{
		Title: "The Kid", Year: 1921,
		Torrents: []core.APITorrent{
			{Hash: "y1", Origin: "yts"}, {Hash: "y2", Origin: "yts"},
			{Hash: "ia:maybe", Origin: "archive", Note: note},
		},
	}}
	if p, _ = s.Resolve(ctx, link); p.Film.Selected != "y2" {
		t.Fatalf("repli YTS: %q", p.Film.Selected)
	}
	// A default pointing at a proposed version is not followed.
	f.resolved[link] = core.APIResolved{Kind: "film", Film: &core.APIFilm{
		Title: "The Kid", Year: 1921, Default: "ia:maybe",
		Torrents: []core.APITorrent{{Hash: "ia:maybe", Origin: "archive", Note: note}},
	}}
	if p, _ = s.Resolve(ctx, link); p.Film.Selected != "" {
		t.Fatalf("défaut proposé choisi: %q", p.Film.Selected)
	}
	// The page link is kept only when it is an https archive.org page.
	f.resolved[link] = core.APIResolved{Kind: "film", Film: &core.APIFilm{
		Title: "The Kid", Year: 1921,
		Torrents: []core.APITorrent{
			{Hash: "ia:a", Origin: "archive", Page: "https://archive.org/details/a"},
			{Hash: "ia:b", Origin: "archive", Page: "http://archive.org/details/b"},
			{Hash: "ia:c", Origin: "archive", Page: "https://evil.example/details/c"},
			{Hash: "ia:d", Origin: "archive", Page: "https://archive.org.evil.example/d"},
		},
	}}
	p, _ = s.Resolve(ctx, link)
	if got := []string{p.Film.Versions[0].Page, p.Film.Versions[1].Page, p.Film.Versions[2].Page, p.Film.Versions[3].Page}; !reflect.DeepEqual(got, []string{"https://archive.org/details/a", "", "", ""}) {
		t.Fatalf("pages: %q", got)
	}
}

func TestResolveList(t *testing.T) {
	ctx := context.Background()
	f := newFakeCore()
	link := "https://letterboxd.com/marie/list/cassavetes/"
	f.resolved[link] = core.APIResolved{Kind: "list", List: &core.APIListShort{
		URL: link, Name: "Cassavetes", Folder: "Cassavetes", Parent: "/Users/marie/films", Count: 12,
		Films: []core.APIListFilm{{Slug: "faces", Name: "Faces (1968)"}, {Slug: "husbands", Name: "Husbands (1970)", Skipped: true}},
	}}
	s, _ := newTodown(f)
	p, err := s.Resolve(ctx, link)
	if err != nil {
		t.Fatal(err)
	}
	l := p.List
	if p.Kind != "list" || l == nil || l.Count != "12 films" || l.Location != "~/films/Cassavetes" || l.Parent != "/Users/marie/films" {
		t.Fatalf("liste: %+v", p.List)
	}
	want := []ListFilm{{Slug: "faces", Name: "Faces (1968)", Selected: true}, {Slug: "husbands", Name: "Husbands (1970)"}}
	if !reflect.DeepEqual(l.Films, want) {
		t.Fatalf("films: %+v", l.Films)
	}
}

func TestResolveRefusesOtherLinks(t *testing.T) {
	s, _ := newTodown(newFakeCore())
	for _, l := range []string{"", "bonjour", "https://example.com/film/x/", "https://letterboxd.com.evil.io/film/x/"} {
		if _, err := s.Resolve(context.Background(), l); err == nil || err.Error() != "Ce n'est pas un lien Letterboxd." {
			t.Errorf("%q: %v", l, err)
		}
	}
	for _, l := range []string{"https://boxd.it/abc", "https://www.letterboxd.com/film/x/"} {
		if _, err := s.Resolve(context.Background(), l); err != nil && err.Error() == "Ce n'est pas un lien Letterboxd." {
			t.Errorf("%q refusé", l)
		}
	}
}

func TestStatusRows(t *testing.T) {
	s, _ := newTodown(newFakeCore())
	v, err := s.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	dl, done := v.Rows[0], v.Rows[1]
	if dl.Badge != "50 %" || dl.Icon != "downloading" || !dl.ShowBar || !dl.CanToggle || dl.ToggleLabel != "Mettre en pause" || dl.CanPlay {
		t.Fatalf("en cours: %+v", dl)
	}
	if dl.Line != "1 Go sur 2 Go · ↓ 1,5 Mo/s · 4/9 pairs · 1 h 1 min restantes" {
		t.Fatalf("ligne en cours: %q", dl.Line)
	}
	if done.Badge != "Prêt" || done.Icon != "done" || done.ShowBar || done.CanToggle || !done.CanPlay {
		t.Fatalf("prêt: %+v", done)
	}
	if done.Line != "1,23 Go · mkv + sous-titres FR/EN" {
		t.Fatalf("ligne prête: %q", done.Line)
	}
	if !strings.Contains(v.AddHelp, shortcut("N")) || !strings.Contains(v.AddHint, shortcut("V")) || v.RevealLabel == "" || v.MenuShortcuts != (runtime.GOOS == "darwin") {
		t.Fatalf("textes: %q %q %q", v.AddHelp, v.AddHint, v.RevealLabel)
	}
	if v.Down != "0 Ko/s" || v.Up != "0 Ko/s" || v.Message != "suivi en cours" || !v.EngineOK {
		t.Fatalf("barre d'état: %q %q %q %v", v.Down, v.Up, v.Message, v.EngineOK)
	}
}

func TestRowLabels(t *testing.T) {
	for _, c := range []struct {
		d           core.APIDownload
		badge, line string
		icon        string
	}{
		{core.APIDownload{State: "finished", Size: 512_000, Job: &core.APIJobInfo{State: "processing"}}, "Sous-titres…", "Recherche et synchronisation des sous-titres, création du mkv", "processing"},
		{core.APIDownload{State: "finished", Job: &core.APIJobInfo{State: "failed", Error: "aucun sous-titre"}}, "Échec", "aucun sous-titre", "error"},
		{core.APIDownload{State: "finished", Job: &core.APIJobInfo{State: "failed"}}, "Échec", "Échec du post-traitement", "error"},
		{core.APIDownload{State: "finished", Job: &core.APIJobInfo{State: "quota"}}, "Quota sous-titres", "Quota OpenSubtitles atteint · reprise automatique", "processing"},
		{core.APIDownload{State: "finished", Size: 999, Job: &core.APIJobInfo{State: "pending"}}, "En attente", "999 octets", "finished"},
		{core.APIDownload{State: "finished", Size: 4_200_000}, "Terminé", "4,2 Mo", "finished"},
		{core.APIDownload{State: "checking", Size: 10_000}, "Vérification", "10 Ko", "waiting"},
		{core.APIDownload{State: "queued"}, "En file d'attente", "0 Ko", "waiting"},
		{core.APIDownload{State: "error", Error: "disque plein"}, "Erreur", "disque plein", "error"},
		{core.APIDownload{State: "removed", Job: &core.APIJobInfo{State: "done"}}, "Prêt", "mkv + sous-titres FR/EN", "done"},
		{core.APIDownload{State: "removed", Job: &core.APIJobInfo{State: "pending"}}, "", "Retiré du moteur de téléchargement", "downloading"},
		{core.APIDownload{State: "paused", Size: 3_000_000_000, Left: 1_000_000_000}, "En pause", "2 Go sur 3 Go", "paused"},
	} {
		r := row(c.d)
		if r.Badge != c.badge || r.Line != c.line || r.Icon != c.icon {
			t.Errorf("%s/%v: %q · %q · %q", c.d.State, c.d.Job, r.Badge, r.Line, r.Icon)
		}
	}
}

func TestStatusBarMessages(t *testing.T) {
	ctx := context.Background()
	f := newFakeCore()
	s, _ := newTodown(f)
	f.missing.Importing = "Cassavetes"
	if v, _ := s.Status(ctx); v.Message != "import de « Cassavetes » en cours…" || v.Missing.CanRetry {
		t.Fatalf("import: %q (réessai %v)", v.Message, v.Missing.CanRetry)
	}
	f.missing.Importing = ""
	f.status.Transmission = false
	if v, _ := s.Status(ctx); v.Message != "moteur de téléchargement arrêté" || v.EngineOK {
		t.Fatalf("moteur arrêté: %q", v.Message)
	}
	f.status.Engine, f.status.EngineConfigured = "transmission", "transmission"
	if v, _ := s.Status(ctx); !strings.HasPrefix(v.Message, "transmission-daemon arrêté") || v.EngineHelp != "transmission-daemon arrêté" {
		t.Fatalf("transmission arrêté: %q / %q", v.Message, v.EngineHelp)
	}
	f.status.Transmission = true
	f.status.Paused = true
	if v, _ := s.Status(ctx); v.Message != "tout est en pause" {
		t.Fatalf("pause: %q", v.Message)
	}
}

func TestMissingGroupedByList(t *testing.T) {
	ctx := context.Background()
	f := newFakeCore()
	f.missing.Missing = []lists.Missing{
		{Slug: "a", Name: "A (1960)", List: "L1", URL: "u1", Reason: "pas sur YTS"},
		{Slug: "b", Name: "B (1961)", List: "L2", URL: "u2", Reason: "pas sur YTS"},
		{Slug: "c", Name: "C (1962)", List: "L1", URL: "u1", Reason: "aucune version"},
	}
	s, _ := newTodown(f)
	v, _ := s.Status(ctx)
	if v.MissingCount != 3 || v.MissingHelp != "3 films de listes n'ont pas pu être téléchargés" || !v.Missing.CanRetry {
		t.Fatalf("compte: %d %q", v.MissingCount, v.MissingHelp)
	}
	g := v.Missing.Groups
	if len(g) != 2 || g[0].List != "L1" || len(g[0].Films) != 2 || g[0].Films[1].ID != "u1/c" || g[1].URL != "u2" {
		t.Fatalf("groupes: %+v", g)
	}
	if err := s.RemoveMissing(ctx, []string{"u1/a"}); err != nil || !reflect.DeepEqual(f.removedM, []string{"u1/a"}) {
		t.Fatalf("retrait: %v %v", err, f.removedM)
	}
	if err := s.RetryList(ctx, "u2"); err != nil || !reflect.DeepEqual(f.imported, []string{"u2||as last time"}) {
		t.Fatalf("réessai: %v %v", err, f.imported)
	}
	if err := s.ClearMissing(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Status(ctx); v.MissingCount != 0 || len(v.Missing.Groups) != 0 {
		t.Fatalf("vidé: %+v", v.Missing)
	}
	f.missing.Missing = f.missing.Missing[:0]
	f.missing.Missing = append(f.missing.Missing, lists.Missing{Slug: "a", URL: "u"})
	if v, _ := s.Status(ctx); v.MissingHelp != "1 film de liste n'a pas pu être téléchargé" {
		t.Fatalf("singulier: %q", v.MissingHelp)
	}
}

// A film found on Internet Archive by its title can be checked and added
// from « Non téléchargés »: into its list folder, through AddMissing.
func TestMissingViewArchiveCanAdd(t *testing.T) {
	ctx := context.Background()
	f := newFakeCore()
	f.missing.Missing = []lists.Missing{
		{Slug: "kid", Name: "The Kid (1921)", List: "L", URL: "u", Reason: "Trouvé sur Internet Archive, à vérifier", Film: "https://letterboxd.com/film/the-kid/", Dir: "/films/L", Archive: "ia:kid"},
		{Slug: "b", Name: "B (1961)", List: "L", URL: "u", Reason: "pas sur YTS", Film: "https://letterboxd.com/film/b/"},
	}
	s, _ := newTodown(f)
	v, _ := s.Status(ctx)
	films := v.Missing.Groups[0].Films
	if !films[0].CanAdd || films[0].Link != "https://letterboxd.com/film/the-kid/" {
		t.Fatalf("à vérifier: %+v", films[0])
	}
	if films[1].CanAdd || films[1].Link != "" {
		t.Fatalf("sans Internet Archive: %+v", films[1])
	}
	if err := s.AddMissing(ctx, films[0].ID, "ia:kid"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.addedM, []string{"u/kid|ia:kid"}) || len(f.added) != 0 {
		t.Fatalf("ajout: %v %v", f.addedM, f.added)
	}
}

func TestDeleteConfirmationAndErrors(t *testing.T) {
	c := (&Todown{}).ConfirmDelete(1)
	if c.Title != "Retirer ce film de todown ?" || c.Button != "Retirer" ||
		c.Message != "Les téléchargements en cours sont arrêtés et leurs fichiers partiels effacés. Les films terminés restent sur ton disque." {
		t.Fatalf("1: %+v", c)
	}
	if c := (&Todown{}).ConfirmDelete(3); c.Title != "Retirer ces 3 films de todown ?" {
		t.Fatalf("3: %+v", c)
	}
	f := newFakeCore()
	s, _ := newTodown(f)
	if err := s.Delete(context.Background(), []string{"dl", "done"}); err != nil || !reflect.DeepEqual(f.deleted, []string{"dl", "done"}) {
		t.Fatalf("retrait: %v %v", err, f.deleted)
	}
	f.deleteErr = []string{"Faces: conversion en cours, réessaie dans un instant", "B: x"}
	if err := s.Delete(context.Background(), []string{"done"}); err == nil || err.Error() != "Faces: conversion en cours, réessaie dans un instant\nB: x" {
		t.Fatalf("erreurs: %v", err)
	}
	if err := s.Delete(context.Background(), nil); err != nil {
		t.Fatalf("sélection vide: %v", err)
	}
}

func TestPlayAndReveal(t *testing.T) {
	ctx := context.Background()
	f := newFakeCore()
	f.status.Downloads = append(f.status.Downloads, core.APIDownload{Hash: "gone", State: "removed", Path: "/ailleurs/x"})
	s, o := newTodown(f)
	if err := s.Play(ctx, "done"); err != nil || !reflect.DeepEqual(o.opened, []string{"/films/Faces (1968).mkv"}) {
		t.Fatalf("lecture: %v %v", err, o.opened)
	}
	// Not finished (and nothing on disk yet): Play shows the films folder.
	if err := s.Play(ctx, "dl"); err != nil || len(o.opened) != 2 || o.opened[1] != "/films" {
		t.Fatalf("lecture d'un film pas prêt: %v %v %v", err, o.opened, o.revealed)
	}
	if err := s.Reveal(ctx, "done"); err != nil || o.revealed[0] != "/films/Faces (1968).mkv" {
		t.Fatalf("afficher: %v %v", err, o.revealed)
	}
	// The downloaded files when there is no mkv.
	f.status.Downloads[0].Path = "/films/.partial/Husbands"
	if err := s.Reveal(ctx, "dl"); err != nil || o.revealed[1] != "/films/.partial/Husbands" {
		t.Fatalf("afficher les fichiers: %v %v", err, o.revealed)
	}
	// Nothing on disk: the films folder opens.
	if err := s.Reveal(ctx, "gone"); err != nil || o.opened[2] != "/films" {
		t.Fatalf("afficher sans fichier: %v %v", err, o.opened)
	}
	if err := s.Reveal(ctx, "inconnu"); err == nil {
		t.Fatal("film inconnu affiché")
	}
	if err := s.OpenFilmsDir(ctx); err != nil || len(o.opened) != 4 {
		t.Fatalf("dossier des films: %v %v", err, o.opened)
	}
}

func TestPauseOneRow(t *testing.T) {
	f := newFakeCore()
	s, _ := newTodown(f)
	if err := s.Pause(context.Background(), "dl", true); err != nil || !f.paused["dl"] {
		t.Fatalf("pause: %v %v", err, f.paused)
	}
}

func TestFormat(t *testing.T) {
	for n, want := range map[int64]string{999_600: "1 Mo", 999_960_000: "1 Go", 999_499: "999 Ko", 0: "0 Ko", 999: "999 octets", 1000: "1 Ko", 512_400: "512 Ko", 1_000_000: "1 Mo", 12_340_000: "12,3 Mo", 1_234_000_000: "1,23 Go", 2_000_000_000: "2 Go", 1_500_000_000_000: "1,5 To"} {
		if got := formatBytes(n); got != want {
			t.Errorf("formatBytes(%d) = %q, attendu %q", n, got, want)
		}
	}
	for n, want := range map[int64]string{0: "", 42: "42 s", 120: "2 min", 3700: "1 h 1 min", 90000: "1 j 1 h"} {
		if got := formatETA(n); got != want {
			t.Errorf("formatETA(%d) = %q", n, got)
		}
	}
	if got := shortHome("/Users/marie/films/x", "/Users/marie"); got != "~/films/x" {
		t.Errorf("shortHome = %q", got)
	}
	if got := shortHome("/Users/mariette/x", "/Users/marie"); got != "/Users/mariette/x" {
		t.Errorf("shortHome préfixe = %q", got)
	}
}

func TestStatusConnectError(t *testing.T) {
	s := &Todown{connect: func(context.Context) (todownHost, error) { return nil, errors.New("pas d'hôte") }}
	if _, err := s.Status(context.Background()); err == nil {
		t.Fatal("erreur attendue")
	}
}

// The real files are checked with os.Stat by default.
func TestDefaultExists(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.mkv")
	os.WriteFile(p, nil, 0o644)
	if !fileExists(p) || fileExists(p+".x") {
		t.Fatal("fileExists")
	}
}

func TestShowSettings(t *testing.T) {
	s, _ := newTodown(newFakeCore())
	s.ShowSettings() // no window yet: nothing happens
	shown := 0
	s.showSettings = func() { shown++ }
	s.ShowSettings()
	if shown != 1 {
		t.Fatalf("réglages ouverts %d fois", shown)
	}
}

// After an engine change, the host is restarted as soon as it is idle.
func TestEngineSwitchWaitsForIdleHost(t *testing.T) {
	ctx := context.Background()
	f := newFakeCore()
	s, _ := newTodown(f)
	f.status.EngineConfigured = "transmission"
	f.status.Busy = true
	v, err := s.Status(ctx)
	if err != nil || f.restarts != 0 || v.EngineNote == "" {
		t.Fatalf("occupé: redémarrages %d, note %q (%v)", f.restarts, v.EngineNote, err)
	}
	f.status.Busy = false
	v, err = s.Status(ctx)
	if err != nil || f.restarts != 1 || v.EngineNote != "" {
		t.Fatalf("libre: redémarrages %d, note %q (%v)", f.restarts, v.EngineNote, err)
	}
	if _, err = s.Status(ctx); err != nil || f.restarts != 1 {
		t.Fatalf("relancé deux fois: %d", f.restarts)
	}
	// The background check does the same while the window is hidden.
	f.status.EngineConfigured = "embedded"
	s.switchEngineIfIdle(ctx)
	if f.restarts != 2 || f.status.Engine != "embedded" {
		t.Fatalf("vérification de fond: %d %q", f.restarts, f.status.Engine)
	}
}

func TestCoverMustBeHTTPS(t *testing.T) {
	f := newFakeCore()
	link := "https://letterboxd.com/film/x/"
	for cover, want := range map[string]string{
		"https://yts.mx/c.jpg": "https://yts.mx/c.jpg",
		"http://yts.mx/c.jpg":  "",
		"javascript:alert(1)":  "",
		"file:///etc/passwd":   "",
	} {
		f.resolved[link] = core.APIResolved{Kind: "film", Film: &core.APIFilm{Title: "X", Cover: cover}}
		s, _ := newTodown(f)
		if p, _ := s.Resolve(context.Background(), link); p.Film.Cover != want {
			t.Errorf("%q → %q", cover, p.Film.Cover)
		}
	}
}

func TestTextsFromGo(t *testing.T) {
	v, _ := func() (MainView, error) { s, _ := newTodown(newFakeCore()); return s.Status(context.Background()) }()
	x := v.Texts
	if x.Play != "Lire" || x.Remove != "Retirer…" || x.RemoveSelection != "Retirer la sélection…" || x.RetryList != "Réessayer la liste" ||
		x.Searching != "Recherche…" || x.Adding == "" || x.Starting == "" || x.CheckAndAdd != "Vérifier et ajouter" {
		t.Fatalf("textes: %+v", x)
	}
}

// Brief, step 1: the sheet of an opened .torrent, ready to show.
func TestOpenTorrentView(t *testing.T) {
	ctx := context.Background()
	f := newFakeCore()
	f.status.OutDir = "/Users/marie/Films"
	f.torrents = map[string]core.APITorrentPreview{"abc": {
		Hash: "abc", Name: "Fanny.och.Alexander.1982.1080p", Size: 3_500_000_000, Searching: true,
		Videos: []string{"Fanny och Alexander/Episode 1.mkv", "Fanny och Alexander/Episode 2.mkv", "Fanny och Alexander/Episode 3.mkv", "Fanny och Alexander/Episode 4.mkv"},
	}}
	s, _ := newTodown(f)
	v, err := s.OpenTorrent(ctx, "/Users/marie/Downloads/fanny.torrent")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.opened) != 1 || f.opened[0] != "/Users/marie/Downloads/fanny.torrent" {
		t.Fatalf("ouverts: %v", f.opened)
	}
	if v.Hash != "abc" || v.Size != "3,5 Go" || !v.Searching || v.Status != "Recherche d'informations dans le torrent…" {
		t.Fatalf("vue: %+v", v)
	}
	// Nothing recognized yet: the torrent's name stands for the title.
	if v.Title != "Fanny.och.Alexander.1982.1080p" || v.Year != "" || v.Cover != "" {
		t.Fatalf("sans film: %+v", v)
	}
	if len(v.Videos) != 4 || v.Videos[0] != "Episode 1.mkv" || v.VideosLabel != "4 vidéos : un .mkv chacune, dans un dossier" {
		t.Fatalf("vidéos: %v %q", v.Videos, v.VideosLabel)
	}
	if v.Parent != "/Users/marie/Films" || (runtime.GOOS != "windows" && v.Location != "~/Films") {
		t.Fatalf("emplacement: %q %q", v.Parent, v.Location)
	}

	// The analysis found the film.
	f.torrents["abc"] = core.APITorrentPreview{
		Hash: "abc", Name: "Fanny.och.Alexander.1982.1080p", Size: 3_500_000_000,
		Videos: []string{"x.mkv"}, Note: "Reconnu grâce au fichier .nfo",
		Film: &core.APIFilm{Title: "Fanny et Alexandre", Year: 1982, Cover: "https://img/c.jpg"},
	}
	v, err = s.TorrentPreview(ctx, "abc")
	if err != nil {
		t.Fatal(err)
	}
	if v.Searching || v.Status != "" || v.Title != "Fanny et Alexandre" || v.Year != "1982" || v.Cover != "https://img/c.jpg" || v.Note != "Reconnu grâce au fichier .nfo" {
		t.Fatalf("film trouvé: %+v", v)
	}
	// One video: no list.
	if v.VideosLabel != "" || len(v.Videos) != 1 {
		t.Fatalf("une vidéo: %v %q", v.Videos, v.VideosLabel)
	}
}

// Brief, step 1: « Télécharger » passes the folder and the Letterboxd link
// typed by the user; a link from elsewhere is refused before the host.
func TestStartTorrentPassesLetterboxdOverride(t *testing.T) {
	ctx := context.Background()
	f := newFakeCore()
	s, _ := newTodown(f)
	if err := s.StartTorrent(ctx, "abc", "/Volumes/Externe", "  https://letterboxd.com/film/fanny-and-alexander/ "); err != nil {
		t.Fatal(err)
	}
	if err := s.StartTorrent(ctx, "def", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.StartTorrent(ctx, "ghi", "", "https://example.com/x"); err != ErrNotLetterboxd {
		t.Fatalf("lien d'ailleurs: %v", err)
	}
	want := []string{"abc|/Volumes/Externe|https://letterboxd.com/film/fanny-and-alexander/", "def||"}
	if !reflect.DeepEqual(f.started, want) {
		t.Fatalf("lancés: %v", f.started)
	}
	if err := s.CancelTorrent(ctx, "def"); err != nil || len(f.cancelled) != 1 || f.cancelled[0] != "def" {
		t.Fatalf("annulé: %v %v", err, f.cancelled)
	}
}
