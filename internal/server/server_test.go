package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/zalando/go-keyring"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/core"
	"github.com/abroudoux/todown/internal/engine"
	"github.com/abroudoux/todown/internal/engine/enginetest"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/lists"
	"github.com/abroudoux/todown/internal/version"
)

// isolate points every todown folder to temp folders, so the tests never
// touch the real state, keychain or films.
func isolate(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("TODOWN_STATE_DIR", t.TempDir())
	t.Setenv("TODOWN_DOWNLOAD_DIR", t.TempDir())
	t.Setenv("TODOWN_NO_NOTIFY", "1")
	for _, k := range []string{"OPENSUBTITLES_API_KEY", "OPENSUBTITLES_USERNAME", "OPENSUBTITLES_PASSWORD"} {
		t.Setenv(k, "")
	}
	keyring.MockInit()
}

func newCore(t *testing.T, eng engine.Engine) *core.Core {
	t.Helper()
	c := core.New(config.Config{FilmsDir: filepath.Join(t.TempDir(), "films")}, eng)
	c.PollEvery = 20 * time.Millisecond
	c.Notify = func(string, string) {}
	return c
}

type running struct {
	info Info
	done chan error
	stop context.CancelFunc
}

// start runs s.Serve in the background and waits for its serve.json.
func start(t *testing.T, s *Server) *running {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{done: make(chan error, 1), stop: cancel}
	go func() { r.done <- s.Serve(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		info, err := ReadInfo()
		if err == nil && info.PID == os.Getpid() && info.Port > 0 {
			r.info = info
			break
		}
		select {
		case err := <-r.done:
			t.Fatalf("Serve s'est arrêté au démarrage: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("serve.json jamais écrit")
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Cleanup(func() {
		cancel()
		select {
		case <-r.done:
		case <-time.After(5 * time.Second):
			t.Error("Serve ne s'arrête pas")
		}
	})
	return r
}

func (r *running) url(route string) string {
	return fmt.Sprintf("http://127.0.0.1:%d/%s", r.info.Port, route)
}

// call sends a request with the token and returns the status and body.
func (r *running) call(t *testing.T, method, route string, body any) (int, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, r.url(route), rd)
	req.Header.Set("Authorization", "Bearer "+r.info.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

func encode(v any) []byte {
	var b bytes.Buffer
	json.NewEncoder(&b).Encode(v)
	return b.Bytes()
}

func TestServeRequiresToken(t *testing.T) {
	isolate(t)
	r := start(t, &Server{Core: newCore(t, enginetest.New())})

	for _, auth := range []string{"", "Bearer ", "Bearer mauvais", r.info.Token, "Bearer " + r.info.Token + "x"} {
		req, _ := http.NewRequest("GET", r.url("status"), nil)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("Authorization %q: statut %d, 401 attendu", auth, resp.StatusCode)
		}
		if resp.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Fatal("pas d'en-tête CORS")
		}
	}
	if code, _ := r.call(t, "GET", "status", nil); code != http.StatusOK {
		t.Fatalf("avec le jeton: statut %d", code)
	}
}

func TestServeRejectsForeignHost(t *testing.T) {
	isolate(t)
	r := start(t, &Server{Core: newCore(t, enginetest.New())})
	for host, want := range map[string]int{
		fmt.Sprintf("evil.example:%d", r.info.Port): http.StatusForbidden,
		"127.0.0.1:1":                            http.StatusForbidden,
		fmt.Sprintf("localhost:%d", r.info.Port): http.StatusOK,
		fmt.Sprintf("127.0.0.1:%d", r.info.Port): http.StatusOK,
	} {
		req, _ := http.NewRequest("GET", r.url("ping"), nil)
		req.Host = host
		req.Header.Set("Authorization", "Bearer "+r.info.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("Host %s: statut %d, attendu %d", host, resp.StatusCode, want)
		}
	}
}

func TestServeInfoFile(t *testing.T) {
	isolate(t)
	s := &Server{Core: newCore(t, enginetest.New())}
	r := start(t, s)
	if len(r.info.Token) != 64 {
		t.Fatalf("jeton de %d caractères, 64 attendus (32 octets hex)", len(r.info.Token))
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(InfoPath())
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("serve.json: %v %v, mode 0600 attendu", st.Mode(), err)
		}
	}
	r.stop()
	if err := <-r.done; err != nil {
		t.Fatal(err)
	}
	r.done <- nil // for the cleanup
	if _, err := os.Stat(InfoPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("serve.json doit être retiré à l'arrêt")
	}
}

func TestOnlyOneServer(t *testing.T) {
	isolate(t)
	r := start(t, &Server{Core: newCore(t, enginetest.New())})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := (&Server{Core: newCore(t, enginetest.New())}).Serve(ctx)
	if !errors.Is(err, ErrRunning) {
		t.Fatalf("second Serve: %v, ErrRunning attendu", err)
	}
	if ctx.Err() != nil {
		t.Fatal("le second Serve doit échouer tout de suite")
	}
	info, _ := ReadInfo()
	if info != r.info {
		t.Fatal("le second Serve ne doit pas toucher serve.json")
	}
	if code, _ := r.call(t, "GET", "ping", nil); code != http.StatusOK {
		t.Fatalf("le premier hôte doit continuer de répondre: %d", code)
	}
}

func TestServerStopsWhenIdle(t *testing.T) {
	isolate(t)
	var busy atomic.Bool // core.Busy is tested in core; here, what the host does with it
	busy.Store(true)
	s := &Server{Core: newCore(t, enginetest.New()), IdleAfter: 150 * time.Millisecond, CheckEvery: 10 * time.Millisecond}
	s.busy = busy.Load
	r := start(t, s)

	select {
	case err := <-r.done:
		t.Fatalf("arrêté alors qu'un film se télécharge: %v", err)
	case <-time.After(400 * time.Millisecond):
	}

	r.call(t, "GET", "ping", nil) // the app is open…
	busy.Store(false)             // …and nothing is in progress any more
	// Plus rien en cours, mais l'app est ouverte : ses ping gardent l'hôte.
	for range 20 {
		r.call(t, "GET", "ping", nil)
		select {
		case err := <-r.done:
			t.Fatalf("arrêté alors qu'un client l'appelle: %v", err)
		case <-time.After(25 * time.Millisecond):
		}
	}
	select {
	case err := <-r.done:
		if err != nil {
			t.Fatal(err)
		}
		r.done <- nil
	case <-time.After(3 * time.Second):
		t.Fatal("l'hôte inactif ne s'arrête pas")
	}
	if _, err := os.Stat(InfoPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("serve.json doit être retiré à l'arrêt")
	}
}

func TestServeResetsInterruptedConversions(t *testing.T) {
	isolate(t)
	jobs.SetPaused(true)
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces", Source: "magnet:?xt=urn:btih:aaaa", DownloadDir: t.TempDir()})
	jobs.Set("aaaa", jobs.Running, "")
	r := start(t, &Server{Core: newCore(t, enginetest.New())})
	_, body := r.call(t, "GET", "status", nil)
	var s core.APIStatus
	json.Unmarshal(body, &s)
	if len(s.Downloads) != 1 || s.Downloads[0].Job == nil || s.Downloads[0].Job.State != "pending" {
		t.Fatalf("un film resté en traitement par un hôte arrêté brutalement doit revenir en attente: %s", body)
	}
}

func TestRoutesAnswerLikeTheCLI(t *testing.T) {
	isolate(t)
	eng := enginetest.New()
	c := newCore(t, eng)
	agent := true
	r := start(t, &Server{Core: c, Agent: func() bool { return agent }})
	jobs.Add(jobs.Job{Hash: "aaaa", Title: "Faces", Year: 1968, InEngine: true})
	eng.Put(engine.Torrent{Hash: "aaaa", Name: "Faces.1968", State: engine.Downloading, Progress: 0.5, Added: time.Unix(1700000000, 0)})

	want, _ := c.Status()
	want.Agent, want.SubtitlesReady = true, true
	want.Busy = true // a download in progress
	if want.EngineConfigured != "embedded" {
		t.Fatalf("engine_configured = %q", want.EngineConfigured)
	}
	if code, body := r.call(t, "GET", "status", nil); code != 200 || !bytes.Equal(body, encode(want)) {
		t.Fatalf("status = %d %s\nattendu %s", code, body, encode(want))
	}

	if _, body := r.call(t, "GET", "films-dir", nil); string(body) != string(encode(map[string]string{"films_dir": c.FilmsDir()})) {
		t.Fatalf("films-dir = %s", body)
	}
	newDir := filepath.Join(t.TempDir(), "ailleurs")
	if _, body := r.call(t, "POST", "films-dir", map[string]string{"dir": newDir}); !strings.Contains(string(body), "ailleurs") || c.FilmsDir() != newDir {
		t.Fatalf("films-dir %s = %s (Core: %s)", newDir, body, c.FilmsDir())
	}

	missing, _ := c.Missing()
	if _, body := r.call(t, "GET", "missing", nil); !bytes.Equal(body, encode(missing)) {
		t.Fatalf("missing = %s", body)
	}
	for _, route := range []string{"pause-all", "resume-all", "missing-clear"} {
		if code, body := r.call(t, "POST", route, nil); code != 200 || string(body) != "{\"ok\":true}\n" {
			t.Fatalf("%s = %d %s", route, code, body)
		}
	}
	if _, body := r.call(t, "POST", "pause", map[string]string{"hash": "aaaa"}); string(body) != "{\"ok\":true}\n" {
		t.Fatalf("pause = %s", body)
	}
	if got, _ := eng.Get("aaaa"); got.State != engine.Paused {
		t.Fatal("pause non appliquée par l'hôte")
	}

	// Erreurs : {"error": "..."} comme todown json.
	code, body := r.call(t, "POST", "list-import", map[string]string{"link": "https://example.com/pas-une-liste"})
	var e map[string]string
	if code < 400 || json.Unmarshal(body, &e) != nil || e["error"] == "" || len(e) != 1 {
		t.Fatalf("list-import invalide = %d %s", code, body)
	}
	if code, _ := r.call(t, "GET", "inconnue", nil); code != http.StatusNotFound {
		t.Fatalf("route inconnue: %d", code)
	}
}

// Un retrait qui croise un oubli (film déjà parti) réussit.
func TestDeleteOfGoneFilmSucceeds(t *testing.T) {
	isolate(t)
	r := start(t, &Server{Core: newCore(t, enginetest.New())})
	if _, body := r.call(t, "POST", "delete-many", map[string]any{"hashes": []string{"dddd"}}); string(body) != "{\"deleted\":1,\"errors\":[]}\n" {
		t.Fatalf("delete-many = %s", body)
	}
	if _, body := r.call(t, "POST", "delete", map[string]string{"hash": "dddd"}); string(body) != "{\"ok\":true}\n" {
		t.Fatalf("delete = %s", body)
	}
}

func TestSetupInstallStreamsProgress(t *testing.T) {
	isolate(t)
	s := &Server{Core: newCore(t, enginetest.New())}
	s.install = func(ctx context.Context, progress func(tool string, done, total int64)) error {
		progress("ffmpeg", 50, 100)
		progress("ffmpeg", 100, 100)
		return errors.New("plus de réseau")
	}
	r := start(t, s)
	_, body := r.call(t, "POST", "setup/install", nil)
	sc := bufio.NewScanner(bytes.NewReader(body))
	var lines []map[string]any
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("ligne illisible %q", sc.Text())
		}
		lines = append(lines, m)
	}
	if len(lines) < 2 || lines[0]["tool"] != "ffmpeg" || lines[len(lines)-1]["error"] != "plus de réseau" {
		t.Fatalf("flux = %s", body)
	}

	if _, body := r.call(t, "GET", "setup/state", nil); !strings.Contains(string(body), `"opensubtitles":"missing"`) {
		t.Fatalf("setup/state = %s", body)
	}
}

// Arrêté par un signal, l'hôte attend que les imports et les requêtes en
// cours se terminent (après leur avoir demandé de s'arrêter) avant de
// rendre la main : l'appelant ferme ensuite le moteur.
func TestServeWaitsForImportsBeforeReturning(t *testing.T) {
	isolate(t)
	s := &Server{Core: newCore(t, enginetest.New())}
	s.shutdownTimeout = 50 * time.Millisecond
	var ended atomic.Int32
	started := make(chan struct{}, 2)
	s.importList = func(ctx context.Context, link, parent string, _ []string) (lists.Report, error) {
		started <- struct{}{}
		<-ctx.Done()
		time.Sleep(200 * time.Millisecond) // finishes the film being added
		ended.Add(1)
		return lists.Report{}, ctx.Err()
	}
	r := start(t, s)
	link := map[string]any{"link": "https://letterboxd.com/u/list/x/"}
	if code, body := r.call(t, "POST", "list-import", link); code != 200 {
		t.Fatalf("list-import = %d %s", code, body)
	}
	go func() { // its answer does not matter: the host stops meanwhile
		req, _ := http.NewRequest("POST", r.url("list-import"), strings.NewReader(`{"link":"https://letterboxd.com/u/list/x/","wait":true}`))
		req.Header.Set("Authorization", "Bearer "+r.info.Token)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	<-started
	<-started

	r.stop()
	if err := <-r.done; err != nil {
		t.Fatal(err)
	}
	r.done <- nil
	if n := ended.Load(); n != 2 {
		t.Fatalf("Serve a rendu la main avec %d import(s) encore en cours", 2-n)
	}
}

func TestServeRewritesMissingInfo(t *testing.T) {
	isolate(t)
	r := start(t, &Server{Core: newCore(t, enginetest.New()), CheckEvery: 10 * time.Millisecond})
	os.Remove(InfoPath())
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if info, err := ReadInfo(); err == nil {
			if info != r.info {
				t.Fatalf("serve.json réécrit autrement: %+v", info)
			}
			return
		}
	}
	t.Fatal("serve.json disparu jamais réécrit")
}

func TestPingGivesVersion(t *testing.T) {
	isolate(t)
	old := version.Version
	version.Version = "1.2.0"
	t.Cleanup(func() { version.Version = old })
	r := start(t, &Server{Core: newCore(t, enginetest.New())})
	status, body := r.call(t, "GET", "ping", nil)
	var p struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}
	if status != http.StatusOK || json.Unmarshal(body, &p) != nil || !p.OK || p.Version != "1.2.0" {
		t.Fatalf("ping: %d %s", status, body)
	}
}

func TestShutdownRouteStopsGracefully(t *testing.T) {
	isolate(t)
	r := start(t, &Server{Core: newCore(t, enginetest.New())})

	// Without the token: refused, the host keeps running.
	resp, err := http.Post(r.url("shutdown"), "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("sans jeton: %d", resp.StatusCode)
	}

	if status, body := r.call(t, "POST", "shutdown", nil); status != http.StatusOK {
		t.Fatalf("shutdown: %d %s", status, body)
	}
	select {
	case err := <-r.done:
		if err != nil {
			t.Fatal(err)
		}
		r.done <- nil
	case <-time.After(5 * time.Second):
		t.Fatal("l'hôte ne s'arrête pas après /shutdown")
	}
	if _, err := os.Stat(InfoPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("serve.json doit être retiré à l'arrêt")
	}
}

func TestSettingsRoutes(t *testing.T) {
	isolate(t)
	s := &Server{Core: newCore(t, enginetest.New())}
	reinstalled := false
	s.reinstall = func(ctx context.Context, progress func(tool string, done, total int64)) error {
		reinstalled = true
		progress("ffmpeg", 10, 10)
		return nil
	}
	s.install = func(context.Context, func(string, int64, int64)) error {
		t.Error("force: InstallMissing appelé au lieu de la réinstallation")
		return nil
	}
	r := start(t, s)

	_, body := r.call(t, "POST", "setup/install", map[string]bool{"force": true})
	if !reinstalled || !strings.HasSuffix(string(body), "{\"ok\":true}\n") {
		t.Fatalf("réinstallation = %v %s", reinstalled, body)
	}

	if code, body := r.call(t, "POST", "setup/engine", map[string]string{"engine": "transmission"}); code != 200 || string(body) != "{\"ok\":true}\n" {
		t.Fatalf("setup/engine = %d %s", code, body)
	}
	if _, body := r.call(t, "GET", "setup/state", nil); !strings.Contains(string(body), `"engine":"transmission"`) {
		t.Fatalf("setup/state = %s", body)
	}
	if code, _ := r.call(t, "POST", "setup/engine", map[string]string{"engine": "autre"}); code < 400 {
		t.Fatalf("moteur inconnu: %d", code)
	}

	keyring.Set("todown", "opensubtitles-user", "moi")
	if code, body := r.call(t, "POST", "setup/opensubtitles/clear", nil); code != 200 || string(body) != "{\"ok\":true}\n" {
		t.Fatalf("setup/opensubtitles/clear = %d %s", code, body)
	}
	if _, body := r.call(t, "GET", "setup/state", nil); !strings.Contains(string(body), `"opensubtitles":"missing"`) {
		t.Fatalf("compte encore là: %s", body)
	}
}

// The app switches engines once the host is idle: /status says when.
func TestStatusSaysWhenHostIsBusy(t *testing.T) {
	isolate(t)
	s := &Server{Core: newCore(t, enginetest.New())}
	busy := true
	s.busy = func() bool { return busy }
	r := start(t, s)
	if _, body := r.call(t, "GET", "status", nil); !strings.Contains(string(body), `"busy":true`) {
		t.Fatalf("occupé: %s", body)
	}
	busy = false
	if _, body := r.call(t, "GET", "status", nil); !strings.Contains(string(body), `"busy":false`) {
		t.Fatalf("libre: %s", body)
	}
	r.call(t, "POST", "setup/engine", map[string]string{"engine": "transmission"})
	if _, body := r.call(t, "GET", "status", nil); !strings.Contains(string(body), `"engine":"embedded"`) || !strings.Contains(string(body), `"engine_configured":"transmission"`) {
		t.Fatalf("moteur choisi: %s", body)
	}
}

// writeTorrent makes a .torrent with two files: a video and a .nfo. Its name
// has no year: nothing to look up on the network.
func writeTorrent(t *testing.T, name string) (string, string) {
	t.Helper()
	info := metainfo.Info{Name: name, PieceLength: 16384, Files: []metainfo.FileInfo{
		{Length: 300 << 20, Path: []string{"clip.mp4"}},
		{Length: 512, Path: []string{"info.nfo"}},
	}}
	info.Pieces = make([]byte, 20*(((300<<20)+512+16383)/16384))
	ib, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	data, err := bencode.Marshal(metainfo.MetaInfo{InfoBytes: ib})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), name+".torrent")
	os.WriteFile(p, data, 0o644)
	mi, _ := metainfo.Load(bytes.NewReader(data))
	return p, mi.HashInfoBytes().HexString()
}

func TestTorrentRoutes(t *testing.T) {
	isolate(t)
	eng := enginetest.New()
	c := newCore(t, eng)
	r := start(t, &Server{Core: c})
	p, h := writeTorrent(t, "Clip_Sans_Annee")

	code, body := r.call(t, "POST", "torrent/open", map[string]string{"path": p})
	var prev core.APITorrentPreview
	if code != 200 || json.Unmarshal(body, &prev) != nil || prev.Hash != h || !prev.Searching || len(prev.Videos) != 1 {
		t.Fatalf("torrent/open = %d %s", code, body)
	}
	if w, _ := eng.Wanted(h); len(w) != 1 || w[0] != 1 {
		t.Fatalf("fichiers voulus pendant l'analyse = %v", w)
	}
	want, _ := c.TorrentPreview(h)
	if code, body := r.call(t, "GET", "torrent/preview?hash="+h, nil); code != 200 || !bytes.Equal(body, encode(want)) {
		t.Fatalf("torrent/preview = %d %s", code, body)
	}
	if code, body := r.call(t, "POST", "torrent/cancel", map[string]string{"hash": h}); code != 200 || string(body) != "{\"ok\":true}\n" {
		t.Fatalf("torrent/cancel = %d %s", code, body)
	}
	if _, err := eng.Get(h); err == nil {
		t.Fatal("torrent annulé resté dans le moteur")
	}
	if code, _ := r.call(t, "GET", "torrent/preview?hash="+h, nil); code < 400 {
		t.Fatalf("aperçu d'une analyse annulée = %d", code)
	}

	r.call(t, "POST", "torrent/open", map[string]string{"path": p})
	out := filepath.Join(t.TempDir(), "films")
	code, body = r.call(t, "POST", "torrent/start", map[string]string{"hash": h, "out_dir": out})
	var j core.APIJob
	if code != 200 || json.Unmarshal(body, &j) != nil || j.Hash != h || j.Name != "Clip Sans Annee" {
		t.Fatalf("torrent/start = %d %s", code, body)
	}
	if w, _ := eng.Wanted(h); len(w) != 1 || w[0] != 0 {
		t.Fatalf("fichiers voulus après Télécharger = %v", w)
	}
	if l, _ := jobs.List(); len(l) != 1 || l[0].OutDir != out {
		t.Fatalf("jobs = %+v", l)
	}
}

// An analysis left by a host that stopped is removed by the next one.
func TestServeDropsStaleAnalyses(t *testing.T) {
	isolate(t)
	eng := enginetest.New()
	c := newCore(t, eng)
	p, h := writeTorrent(t, "Clip_Sans_Annee")
	if _, err := c.OpenTorrent(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	start(t, &Server{Core: newCore(t, eng)})
	if _, err := eng.Get(h); err == nil {
		t.Fatal("analyse abandonnée restée dans le moteur")
	}
}
