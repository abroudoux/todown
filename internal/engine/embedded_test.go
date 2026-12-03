package engine

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"golang.org/x/time/rate"
)

// localOnly keeps test clients on the loopback interface: no DHT, trackers,
// UPnP, local discovery or fixed port.
func localOnly(cfg *torrent.ClientConfig) {
	cfg.ListenPort = 0
	cfg.ListenHost = func(string) string { return "127.0.0.1" }
	cfg.NoDHT = true
	cfg.DisableTrackers = true
	cfg.NoDefaultPortForwarding = true
	cfg.DisableIPv6 = true
	cfg.DisableWebseeds = true
	cfg.DisableWebtorrent = true
	cfg.LocalServiceDiscovery = nil
}

func openTestEngine(t *testing.T, dataDir string) *embeddedEngine {
	t.Helper()
	e, err := newEmbedded(dataDir, localOnly)
	if err != nil {
		t.Fatalf("newEmbedded: %v", err)
	}
	return e
}

type fixture struct {
	content []byte
	torrent []byte // .torrent file bytes
	hash    string
	name    string
	srcDir  string
}

// makeFixture writes a 2 MB random file and builds its .torrent.
func makeFixture(t *testing.T) fixture {
	t.Helper()
	src := t.TempDir()
	content := make([]byte, 2<<20)
	if _, err := rand.Read(content); err != nil {
		t.Fatal(err)
	}
	name := "film.mkv"
	if err := os.WriteFile(filepath.Join(src, name), content, 0o644); err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{PieceLength: 256 << 10}
	if err := info.BuildFromFilePath(filepath.Join(src, name)); err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{}
	var err error
	if mi.InfoBytes, err = bencode.Marshal(info); err != nil {
		t.Fatal(err)
	}
	data, err := bencode.Marshal(mi)
	if err != nil {
		t.Fatal(err)
	}
	return fixture{content, data, mi.HashInfoBytes().HexString(), name, src}
}

// startSeeder runs a second, independent client that seeds the fixture.
func startSeeder(t *testing.T, f fixture) (*torrent.Client, *torrent.Torrent) {
	t.Helper()
	cfg := torrent.NewDefaultClientConfig()
	localOnly(cfg)
	cfg.Seed = true
	cfg.DataDir = f.srcDir
	cfg.DefaultStorage = storage.NewFileOpts(storage.NewFileClientOpts{
		ClientBaseDir:   f.srcDir,
		PieceCompletion: storage.NewMapPieceCompletion(),
		UsePartFiles:    falseOpt(),
	})
	cl, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatalf("seeder: %v", err)
	}
	t.Cleanup(func() { cl.Close() })
	mi, err := metainfo.Load(bytes.NewReader(f.torrent))
	if err != nil {
		t.Fatal(err)
	}
	tt, err := cl.AddTorrent(mi)
	if err != nil {
		t.Fatal(err)
	}
	<-tt.GotInfo()
	if err := tt.VerifyData(); err != nil {
		t.Fatal(err)
	}
	if !tt.Complete().Bool() {
		t.Fatal("le seeder n'a pas le fichier complet")
	}
	return cl, tt
}

// connect points the engine's torrent at the seeder (no DHT or tracker here).
func connect(t *testing.T, e *embeddedEngine, hash string, seeder *torrent.Client) {
	t.Helper()
	tt, ok := e.cl.Torrent(metainfo.NewHashFromHex(hash))
	if !ok {
		t.Fatal("torrent absent du client")
	}
	tt.AddClientPeer(seeder)
}

func waitState(t *testing.T, e Engine, hash string, want State, timeout time.Duration) Torrent {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last Torrent
	for time.Now().Before(deadline) {
		tr, err := e.Get(hash)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if tr.State == want {
			return tr
		}
		last = tr
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("état %v non atteint en %v, dernier : %+v", want, timeout, last)
	return last
}

func TestEmbeddedDownloadsFromLocalSeeder(t *testing.T) {
	f := makeFixture(t)
	seedCl, _ := startSeeder(t, f)
	e := openTestEngine(t, t.TempDir())
	defer e.Close()

	dl := t.TempDir()
	hash, err := e.AddMetainfo(f.torrent, dl)
	if err != nil {
		t.Fatalf("AddMetainfo: %v", err)
	}
	if hash != f.hash {
		t.Fatalf("hash = %q, attendu %q", hash, f.hash)
	}
	// Adding the same torrent again is not an error.
	if again, err := e.AddMetainfo(f.torrent, dl); err != nil || again != hash {
		t.Fatalf("second ajout = %q, %v", again, err)
	}
	connect(t, e, hash, seedCl)

	tr := waitState(t, e, hash, Done, 30*time.Second)
	if tr.Progress != 1 || tr.Left != 0 || tr.Size != int64(len(f.content)) {
		t.Fatalf("torrent terminé incohérent : %+v", tr)
	}
	if tr.Path != filepath.Join(dl, f.name) || tr.Name != f.name {
		t.Fatalf("Path = %q, Name = %q", tr.Path, tr.Name)
	}
	got, err := os.ReadFile(tr.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, f.content) {
		t.Fatal("le fichier téléchargé diffère de l'original")
	}
}

func TestEmbeddedResumesAfterRestart(t *testing.T) {
	f := makeFixture(t)
	dataDir := t.TempDir()
	dl := t.TempDir()
	const magnet = "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=Autre+Film"

	e := openTestEngine(t, dataDir)
	paused, err := e.AddMetainfo(f.torrent, dl)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Stop(paused); err != nil {
		t.Fatal(err)
	}
	if err := e.SetUploadLimit(paused, 20); err != nil {
		t.Fatal(err)
	}
	active, err := e.AddMagnet(magnet, dl)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "torrents.db")); err != nil {
		t.Fatalf("torrents.db absent : %v", err)
	}

	e2 := openTestEngine(t, dataDir)
	defer e2.Close()
	list, err := e2.List()
	if err != nil {
		t.Fatal(err)
	}
	byHash := map[string]Torrent{}
	for _, tr := range list {
		byHash[tr.Hash] = tr
	}
	p, ok := byHash[paused]
	if !ok {
		t.Fatalf("%s absent après redémarrage : %+v", paused, list)
	}
	if p.State != Paused || p.Name != f.name || p.Size != int64(len(f.content)) || p.Path != filepath.Join(dl, f.name) {
		t.Fatalf("torrent en pause mal restauré : %+v", p)
	}
	if e2.entries[paused].UploadKbps != 20 {
		t.Fatalf("limite d'envoi perdue : %d", e2.entries[paused].UploadKbps)
	}
	a, ok := byHash[active]
	if !ok || active != "0123456789abcdef0123456789abcdef01234567" {
		t.Fatalf("magnet %q absent après redémarrage : %+v", active, list)
	}
	if a.State != Downloading {
		t.Fatalf("magnet restauré dans l'état %v", a.State)
	}
	// The resumed torrent can be started again.
	if err := e2.Start(paused); err != nil {
		t.Fatal(err)
	}
	if tr, _ := e2.Get(paused); tr.State == Paused {
		t.Fatalf("toujours en pause après Start : %+v", tr)
	}
}

func TestEmbeddedStopsSeedingWhenDone(t *testing.T) {
	f := makeFixture(t)
	seedCl, _ := startSeeder(t, f)
	e := openTestEngine(t, t.TempDir())
	defer e.Close()

	hash, err := e.AddMetainfo(f.torrent, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SetUploadLimit(hash, 20); err != nil {
		t.Fatal(err)
	}
	if got := e.limiter.Limit(); got != 20000 {
		t.Fatalf("limite d'envoi pendant le téléchargement = %v, attendu 20000 o/s", got)
	}
	connect(t, e, hash, seedCl)
	tr := waitState(t, e, hash, Done, 30*time.Second)
	if tr.Up != 0 {
		t.Fatalf("envoi non nul après la fin : %d", tr.Up)
	}
	ih := metainfo.NewHashFromHex(hash)
	if _, ok := e.cl.Torrent(ih); ok {
		t.Fatal("le torrent terminé est encore dans le client : il seede")
	}
	seedCl.Close()

	// A fresh leecher that only knows the engine gets nothing from it.
	cfg := torrent.NewDefaultClientConfig()
	localOnly(cfg)
	leechDir := t.TempDir()
	cfg.DefaultStorage = storage.NewFileOpts(storage.NewFileClientOpts{
		ClientBaseDir:   leechDir,
		PieceCompletion: storage.NewMapPieceCompletion(),
		UsePartFiles:    falseOpt(),
	})
	leech, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer leech.Close()
	mi, _ := metainfo.Load(bytes.NewReader(f.torrent))
	lt, err := leech.AddTorrent(mi)
	if err != nil {
		t.Fatal(err)
	}
	lt.DownloadAll()
	lt.AddClientPeer(e.cl)
	time.Sleep(2 * time.Second)
	if n := lt.BytesCompleted(); n != 0 {
		t.Fatalf("le moteur a envoyé %d octets après la fin du téléchargement", n)
	}
	if e.limiter.Limit() != unlimitedRate {
		t.Fatalf("limite d'envoi non levée sans téléchargement actif : %v", e.limiter.Limit())
	}
}

func TestEmbeddedVerifiesExistingDataAndRemovesOnlyItsFiles(t *testing.T) {
	f := makeFixture(t)
	dl := t.TempDir()
	if err := os.WriteFile(filepath.Join(dl, f.name), f.content, 0o644); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dl, "autre.txt")
	if err := os.WriteFile(other, []byte("à garder"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := openTestEngine(t, t.TempDir())
	defer e.Close()

	hash, err := e.AddMetainfo(f.torrent, dl)
	if err != nil {
		t.Fatal(err)
	}
	// No peer at all: the data already on disk is verified, not downloaded.
	waitState(t, e, hash, Done, 15*time.Second)

	if err := e.Remove(hash, true); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dl, f.name)); !os.IsNotExist(err) {
		t.Fatalf("fichier du torrent non supprimé : %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("un fichier étranger au torrent a été touché : %v", err)
	}
	if _, err := e.Get(hash); err == nil {
		t.Fatal("Get réussit encore après Remove")
	}
	list, _ := e.List()
	if len(list) != 0 {
		t.Fatalf("List après Remove = %+v", list)
	}
}

func TestEmbeddedUploadLimitIsSumOfActiveTorrents(t *testing.T) {
	e := openTestEngine(t, t.TempDir())
	defer e.Close()
	dl := t.TempDir()
	magnet := func(c byte) string {
		return "magnet:?xt=urn:btih:" + string(bytes.Repeat([]byte{c}, 40))
	}
	check := func(step string, want rate.Limit) {
		t.Helper()
		got := e.limiter.Limit()
		if got == rate.Inf {
			t.Fatalf("%s : le limiteur est infini", step)
		}
		if e.limiter.Burst() != uploadBurst {
			t.Fatalf("%s : burst = %d, attendu %d", step, e.limiter.Burst(), uploadBurst)
		}
		if got != want {
			t.Fatalf("%s : limite = %v, attendu %v", step, got, want)
		}
	}
	check("au départ", unlimitedRate)

	a, _ := e.AddMagnet(magnet('a'), dl)
	b, _ := e.AddMagnet(magnet('b'), dl)
	check("deux torrents sans limite", unlimitedRate)
	e.SetUploadLimit(a, 20)
	check("un limité, un illimité", unlimitedRate)
	e.SetUploadLimit(b, 20)
	check("deux torrents à 20 Ko/s", 40000)

	c, _ := e.AddMagnet(magnet('c'), dl)
	check("un troisième sans limite", unlimitedRate)
	if err := e.Stop(c); err != nil {
		t.Fatal(err)
	}
	check("troisième en pause", 40000)
	e.Stop(a)
	check("un seul actif", 20000)
	e.Stop(b)
	check("aucun actif", unlimitedRate)
	e.Start(a, b)
	check("deux repris", 40000)
	e.Remove(a, false)
	check("un supprimé", 20000)
}

func TestEmbeddedMultiFileTorrentRemovePrunesItsDirs(t *testing.T) {
	src := t.TempDir()
	pack := filepath.Join(src, "Pack")
	files := map[string][]byte{
		"a.mkv":          make([]byte, 300<<10),
		"sub/deep/b.srt": make([]byte, 100<<10),
		"sub/c.nfo":      make([]byte, 10<<10),
	}
	for rel, data := range files {
		rand.Read(data)
		p := filepath.Join(pack, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info := metainfo.Info{PieceLength: 64 << 10}
	if err := info.BuildFromFilePath(pack); err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{}
	mi.InfoBytes, _ = bencode.Marshal(info)
	data, _ := bencode.Marshal(mi)

	// The download dir already holds the data, plus an unrelated file and an
	// unrelated file inside the torrent's own folder.
	dl := t.TempDir()
	if err := os.CopyFS(dl, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(dl, "autre.txt")
	inPack := filepath.Join(dl, "Pack", "sub", "perso.txt")
	for _, p := range []string{foreign, inPack} {
		if err := os.WriteFile(p, []byte("à garder"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	e := openTestEngine(t, t.TempDir())
	defer e.Close()
	hash, err := e.AddMetainfo(data, dl)
	if err != nil {
		t.Fatal(err)
	}
	tr := waitState(t, e, hash, Done, 15*time.Second)
	if tr.Path != filepath.Join(dl, "Pack") || tr.Name != "Pack" {
		t.Fatalf("Path = %q, Name = %q", tr.Path, tr.Name)
	}
	if err := e.Remove(hash, true); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	for rel := range files {
		if _, err := os.Stat(filepath.Join(dl, "Pack", filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Fatalf("%s non supprimé : %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dl, "Pack", "sub", "deep")); !os.IsNotExist(err) {
		t.Fatalf("dossier vide sub/deep non supprimé : %v", err)
	}
	// sub still holds perso.txt, so sub and Pack stay.
	for _, p := range []string{foreign, inPack} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("fichier étranger touché : %v", err)
		}
	}

	// Without the foreign file, the whole tree goes.
	os.Remove(inPack)
	deleteTorrentFiles(dl, &info)
	if _, err := os.Stat(filepath.Join(dl, "Pack")); !os.IsNotExist(err) {
		t.Fatalf("dossier Pack vide non supprimé : %v", err)
	}
	if _, err := os.Stat(dl); err != nil {
		t.Fatalf("le dossier de téléchargement a été supprimé : %v", err)
	}
}

func TestDeleteTorrentFilesNeverLeavesDir(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "dl")
	if err := os.MkdirAll(filepath.Join(dir, "Film"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "x")
	outsideDir := filepath.Join(base, "y")
	os.MkdirAll(outsideDir, 0o755)
	inside := filepath.Join(dir, "Film", "ok.mkv")
	for _, p := range []string{outside, inside} {
		if err := os.WriteFile(p, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info := &metainfo.Info{
		Name: "Film",
		Files: []metainfo.FileInfo{
			{Path: []string{"..", "..", "x"}, Length: 4},
			{Path: []string{"..", "..", "y"}, Length: 4},
			{Path: []string{"ok.mkv"}, Length: 4},
		},
	}
	if err := deleteTorrentFiles(dir, info); err != nil {
		t.Fatalf("deleteTorrentFiles: %v", err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("fichier hors du dossier supprimé : %v", err)
	}
	if _, err := os.Stat(outsideDir); err != nil {
		t.Fatalf("dossier hors du dossier supprimé : %v", err)
	}
	if _, err := os.Stat(inside); !os.IsNotExist(err) {
		t.Fatalf("fichier du torrent non supprimé : %v", err)
	}
	// A name that escapes dir is refused too.
	os.WriteFile(outside, []byte("data"), 0o644)
	deleteTorrentFiles(dir, &metainfo.Info{Name: "..", Files: []metainfo.FileInfo{{Path: []string{"x"}, Length: 4}}})
	deleteTorrentFiles(dir, &metainfo.Info{Name: "../x", Length: 4})
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("nom de torrent hors du dossier : fichier supprimé : %v", err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("dossier de téléchargement supprimé : %v", err)
	}
}

// makeMultiFixture builds a 3-file torrent whose files each fill whole
// pieces, so that downloading one file never completes a piece of another.
func makeMultiFixture(t *testing.T) (fixture, []string) {
	t.Helper()
	src := t.TempDir()
	pack := filepath.Join(src, "Pack")
	names := []string{"a.nfo", "b.mkv", "c.txt"}
	for _, n := range names {
		data := make([]byte, 128<<10)
		rand.Read(data)
		if err := os.MkdirAll(pack, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pack, n), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info := metainfo.Info{PieceLength: 64 << 10}
	if err := info.BuildFromFilePath(pack); err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{}
	mi.InfoBytes, _ = bencode.Marshal(info)
	data, _ := bencode.Marshal(mi)
	return fixture{torrent: data, hash: mi.HashInfoBytes().HexString(), name: "Pack", srcDir: src}, names
}

func checkFiles(t *testing.T, e Engine, hash string, names []string, wanted map[int]bool) {
	t.Helper()
	files, err := e.Files(hash)
	if err != nil {
		t.Fatalf("Files: %v", err)
	}
	if len(files) != len(names) {
		t.Fatalf("Files = %+v", files)
	}
	for i, f := range files {
		if f.Index != i || f.Path != names[i] || f.Size != 128<<10 {
			t.Fatalf("fichier %d = %+v", i, f)
		}
		if wanted[i] && f.Done != f.Size {
			t.Fatalf("fichier voulu %d incomplet : %+v", i, f)
		}
		if !wanted[i] && f.Done != 0 {
			t.Fatalf("fichier non voulu %d téléchargé : %+v", i, f)
		}
	}
}

func TestEmbeddedSetWanted(t *testing.T) {
	f, names := makeMultiFixture(t)
	seedCl, _ := startSeeder(t, f)
	dataDir, dl := t.TempDir(), t.TempDir()

	e := openTestEngine(t, dataDir)
	hash, err := e.AddMetainfo(f.torrent, dl)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SetWanted(hash, []int{1}); err != nil {
		t.Fatalf("SetWanted: %v", err)
	}
	if err := e.SetWanted(hash, []int{3}); err == nil {
		t.Fatal("SetWanted accepte un index hors du torrent")
	}
	checkFiles(t, e, hash, names, nil)
	// The selection survives a restart, before anything was downloaded.
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e2 := openTestEngine(t, dataDir)
	defer e2.Close()
	connect(t, e2, hash, seedCl)

	tr := waitState(t, e2, hash, Done, 30*time.Second)
	if tr.Size != 128<<10 || tr.Progress != 1 || tr.Left != 0 {
		t.Fatalf("taille ou progression hors sélection : %+v", tr)
	}
	checkFiles(t, e2, hash, names, map[int]bool{1: true})
	if _, ok := e2.cl.Torrent(metainfo.NewHashFromHex(hash)); ok {
		t.Fatal("le torrent terminé est encore dans le client : il seede")
	}

	// Wanting more files of a finished torrent downloads them.
	if err := e2.SetWanted(hash, nil); err != nil {
		t.Fatal(err)
	}
	if tr, _ := e2.Get(hash); tr.State == Done {
		t.Fatalf("toujours terminé avec des fichiers voulus manquants : %+v", tr)
	}
	connect(t, e2, hash, seedCl)
	tr = waitState(t, e2, hash, Done, 30*time.Second)
	if tr.Size != 3*128<<10 {
		t.Fatalf("taille après sélection de tout = %d", tr.Size)
	}
	checkFiles(t, e2, hash, names, map[int]bool{0: true, 1: true, 2: true})
}

func TestEmbeddedSetWantedNothingSurvivesRestart(t *testing.T) {
	dataDir := t.TempDir()
	const magnet = "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"
	e := openTestEngine(t, dataDir)
	hash, err := e.AddMagnet(magnet, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Files(hash); err == nil {
		t.Fatal("Files réussit sans la liste des fichiers")
	}
	// Before the metainfo is known, any index is accepted.
	if err := e.SetWanted(hash, []int{}); err != nil {
		t.Fatal(err)
	}
	e.Close()
	e2 := openTestEngine(t, dataDir)
	defer e2.Close()
	en := e2.entries[hash]
	if !en.Selective || len(en.Wanted) != 0 {
		t.Fatalf("sélection vide perdue au redémarrage : %+v", en.record)
	}
}
