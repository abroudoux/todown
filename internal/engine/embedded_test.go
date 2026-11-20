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
