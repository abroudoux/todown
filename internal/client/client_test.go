package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/zalando/go-keyring"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/core"
	"github.com/abroudoux/todown/internal/engine/enginetest"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/server"
	"github.com/abroudoux/todown/internal/version"
)

// TestMain doubles as the host executable: Spawn runs `<exe> __serve`, and
// in the tests <exe> is this test binary. It then serves a Core over an
// in-memory engine, in the temp state folder of the test (environment).
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "__serve" {
		if v := os.Getenv("TODOWN_TEST_HOST_VERSION"); v != "" {
			version.Version = v
		}
		keyring.MockInit() // never the real keyring, in the host either
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		c := core.New(config.Load(), enginetest.New())
		c.Notify = func(string, string) {}
		s := &server.Server{Core: c, IdleAfter: 30 * time.Second, Logf: func(f string, a ...any) { fmt.Printf(f+"\n", a...) }}
		if err := s.Serve(ctx); err != nil {
			fmt.Println("erreur:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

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
	keyring.MockInit()
}

// killHost stops the host started by a test.
func killHost(t *testing.T) {
	t.Helper()
	info, err := server.ReadInfo()
	if err != nil || info.PID == os.Getpid() {
		return
	}
	if p, err := os.FindProcess(info.PID); err == nil {
		p.Signal(os.Interrupt)
		for range 100 { // serve.json goes when it has stopped
			if _, err := os.Stat(server.InfoPath()); err != nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		p.Kill()
	}
}

func TestClientStartsServerWhenAbsent(t *testing.T) {
	isolate(t)
	t.Cleanup(func() { killHost(t) })

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, err := Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	info, err := server.ReadInfo()
	if err != nil || info.PID == os.Getpid() || info.PID == 0 {
		t.Fatalf("l'hôte doit tourner dans un autre processus: %+v %v", info, err)
	}
	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Status(ctx); err != nil {
		t.Fatal(err)
	}

	// Un second client trouve le même hôte sans en lancer un autre.
	started := false
	old := StartHost
	StartHost = func() error { started = true; return nil }
	defer func() { StartHost = old }()
	c2, err := Connect(ctx)
	if err != nil || started {
		t.Fatalf("second Connect: %v (lancement: %v)", err, started)
	}
	if c2.Port() != c.Port() {
		t.Fatal("le second client doit joindre le même hôte")
	}
}

func TestDialIgnoresStaleInfo(t *testing.T) {
	isolate(t)
	// serve.json of a host gone: its port answers nothing.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	os.MkdirAll(filepath.Dir(server.InfoPath()), 0o755)
	os.WriteFile(server.InfoPath(), []byte(fmt.Sprintf(`{"port":%d,"token":"x","pid":999999}`, port)), 0o600)

	start := time.Now()
	if _, err := Dial(context.Background()); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Dial = %v, ErrNotRunning attendu", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("un serve.json périmé doit être écarté vite")
	}
}

func TestConnectGivesUpAfterTimeout(t *testing.T) {
	isolate(t)
	oldStart, oldTimeout := StartHost, StartTimeout
	StartHost = func() error { return nil } // never comes up
	StartTimeout = 300 * time.Millisecond
	defer func() { StartHost, StartTimeout = oldStart, oldTimeout }()
	if _, err := Connect(context.Background()); err == nil {
		t.Fatal("Connect doit échouer quand l'hôte ne démarre pas")
	}
}

func TestClientErrorsCarryServerMessage(t *testing.T) {
	isolate(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := core.New(config.Config{FilmsDir: t.TempDir()}, enginetest.New())
	c.Notify = func(string, string) {}
	done := make(chan error, 1)
	go func() { done <- (&server.Server{Core: c}).Serve(ctx) }()
	defer func() { cancel(); <-done }()

	var cl *Client
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		var err error
		if cl, err = Dial(ctx); err == nil {
			break
		}
	}
	if cl == nil {
		t.Fatal("hôte injoignable")
	}
	_, err := cl.Call(ctx, "POST", "list-import", map[string]string{"link": "https://example.com/x"})
	var e *Error
	if !errors.As(err, &e) || e.Msg == "" {
		t.Fatalf("erreur = %#v", err)
	}
	raw, err := cl.Call(ctx, "POST", "delete-many", map[string]any{"hashes": []string{"dddd"}})
	if err != nil || string(raw) != "{\"deleted\":1,\"errors\":[]}\n" {
		t.Fatalf("delete-many = %s %v", raw, err)
	}
}

// serveHere runs a host in this process; stop stops it and waits.
func serveHere(t *testing.T) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	c := core.New(config.Config{FilmsDir: t.TempDir()}, enginetest.New())
	c.Notify = func(string, string) {}
	done := make(chan error, 1)
	go func() { done <- (&server.Server{Core: c}).Serve(ctx) }()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if i, err := server.ReadInfo(); err == nil && i.PID == os.Getpid() {
			break
		}
	}
	var once sync.Once
	stop = func() { once.Do(func() { cancel(); <-done }) }
	t.Cleanup(stop)
	return stop
}

// Un client qui arrive pendant qu'un hôte s'arrête (il ne répond plus mais
// tient encore le verrou) relance l'hôte une fois le verrou libéré.
func TestConnectWhileHostIsStopping(t *testing.T) {
	isolate(t)
	release, ok, err := jobs.TryLockWatcher() // the stopping host
	if err != nil || !ok {
		t.Fatal("verrou", err)
	}
	var starts atomic.Int32
	old := StartHost
	StartHost = func() error {
		starts.Add(1)
		// As todown __serve: exits at once while the lock is held.
		rel, ok, err := jobs.TryLockWatcher()
		if err != nil || !ok {
			return nil
		}
		t.Cleanup(rel)
		serveHere(t)
		return nil
	}
	defer func() { StartHost = old }()
	time.AfterFunc(1500*time.Millisecond, release) // the old host is gone

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, err := Connect(ctx)
	if err != nil {
		t.Fatalf("Connect: %v (lancements: %d)", err, starts.Load())
	}
	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	if starts.Load() < 2 {
		t.Fatalf("lancements = %d, l'hôte doit être relancé après l'arrêt de l'ancien", starts.Load())
	}
}

// Une requête vers un hôte arrêté entre-temps passe par un nouvel hôte.
func TestRequestReconnectsAfterHostStopped(t *testing.T) {
	isolate(t)
	stopA := serveHere(t)
	c, err := Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	portA := c.Port()
	stopA()
	serveHere(t) // the next host (started by Connect in real life)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := c.Status(ctx); err != nil {
		t.Fatalf("Status après redémarrage de l'hôte: %v", err)
	}
	if c.Port() == portA {
		t.Fatal("le client doit avoir rejoint le nouvel hôte")
	}
}

func TestSpawnRunsHostExe(t *testing.T) {
	isolate(t)
	t.Cleanup(func() { killHost(t) })
	old := HostExe
	t.Cleanup(func() { HostExe = old })

	HostExe = filepath.Join(t.TempDir(), "absent")
	if err := Spawn(); err == nil {
		t.Fatal("Spawn doit lancer HostExe, absent ici")
	}

	// The app gives the todown it ships (here, this test binary).
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	HostExe = exe
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := Connect(ctx); err != nil {
		t.Fatal(err)
	}
}

// hostPID is the pid of the running host.
func hostPID(t *testing.T) int {
	t.Helper()
	info, err := server.ReadInfo()
	if err != nil {
		t.Fatal(err)
	}
	return info.PID
}

func requireVersion(t *testing.T, v string) {
	t.Helper()
	old := RequireVersion
	RequireVersion = v
	t.Cleanup(func() { RequireVersion = old })
}

func TestConnectReusesHostOfSameVersion(t *testing.T) {
	isolate(t)
	t.Cleanup(func() { killHost(t) })
	t.Setenv("TODOWN_TEST_HOST_VERSION", "1.0.0")
	requireVersion(t, "1.0.0")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c.Version() != "1.0.0" {
		t.Fatalf("version = %q", c.Version())
	}
	pid := hostPID(t)
	if _, err := Connect(ctx); err != nil || hostPID(t) != pid {
		t.Fatalf("même version: hôte relancé (%v)", err)
	}
}

func TestConnectReplacesHostOfOtherVersion(t *testing.T) {
	isolate(t)
	t.Cleanup(func() { killHost(t) })
	t.Setenv("TODOWN_TEST_HOST_VERSION", "1.0.0")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := Connect(ctx); err != nil {
		t.Fatal(err)
	}
	oldPID := hostPID(t)

	// The app of version 2 arrives: the old host stops, the new one starts.
	t.Setenv("TODOWN_TEST_HOST_VERSION", "2.0.0")
	requireVersion(t, "2.0.0")
	c, err := Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c.Version() != "2.0.0" || hostPID(t) == oldPID {
		t.Fatalf("version = %q, pid %d (ancien %d)", c.Version(), hostPID(t), oldPID)
	}
}

func TestDevBuildsDoNotRestartEachOther(t *testing.T) {
	isolate(t)
	t.Cleanup(func() { killHost(t) })
	t.Setenv("TODOWN_TEST_HOST_VERSION", "dev")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := Connect(ctx); err != nil {
		t.Fatal(err)
	}
	pid := hostPID(t)
	requireVersion(t, "dev")
	if _, err := Connect(ctx); err != nil || hostPID(t) != pid {
		t.Fatalf("dev contre dev: hôte relancé (%v)", err)
	}
}

func TestConnectReportsHostThatWillNotStop(t *testing.T) {
	isolate(t)
	// An old host: /ping without version, no /shutdown.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ping" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"ok":true}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"commande inconnue: shutdown"}`))
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	os.MkdirAll(filepath.Dir(server.InfoPath()), 0o755)
	os.WriteFile(server.InfoPath(), []byte(fmt.Sprintf(`{"port":%d,"token":"x","pid":999999}`, port)), 0o600)

	requireVersion(t, "2.0.0")
	oldStart, oldStop := StartHost, StopTimeout
	started := false
	StartHost = func() error { started = true; return nil }
	StopTimeout = 300 * time.Millisecond
	t.Cleanup(func() { StartHost, StopTimeout = oldStart, oldStop })

	_, err := Connect(context.Background())
	if err == nil || !strings.Contains(err.Error(), "autre version de todown") || started {
		t.Fatalf("Connect = %v (lancement: %v)", err, started)
	}
}

func TestConnectKeepsNewerHost(t *testing.T) {
	isolate(t)
	t.Cleanup(func() { killHost(t) })
	t.Setenv("TODOWN_TEST_HOST_VERSION", "3.0.0")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := Connect(ctx); err != nil {
		t.Fatal(err)
	}
	pid := hostPID(t)

	// An older app arrives: the newer host (a newer CLI) is kept.
	requireVersion(t, "2.0.0")
	c, err := Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c.Version() != "3.0.0" || hostPID(t) != pid {
		t.Fatalf("hôte plus récent remplacé: version %q, pid %d (avant %d)", c.Version(), hostPID(t), pid)
	}
}

func TestConnectReplacesDevHost(t *testing.T) {
	isolate(t)
	t.Cleanup(func() { killHost(t) })
	t.Setenv("TODOWN_TEST_HOST_VERSION", "dev")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := Connect(ctx); err != nil {
		t.Fatal(err)
	}
	pid := hostPID(t)

	t.Setenv("TODOWN_TEST_HOST_VERSION", "1.0.0")
	requireVersion(t, "1.0.0")
	c, err := Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c.Version() != "1.0.0" || hostPID(t) == pid {
		t.Fatalf("hôte dev gardé: version %q", c.Version())
	}
}

// The host started by Connect is checked too: an older todown that took
// the lock first (an old launchd agent) is not used silently.
func TestConnectRechecksVersionAfterStart(t *testing.T) {
	isolate(t)
	t.Cleanup(func() { killHost(t) })
	t.Setenv("TODOWN_TEST_HOST_VERSION", "1.0.0") // every start gives an old host
	requireVersion(t, "2.0.0")
	starts := 0
	oldStart := StartHost
	StartHost = func() error { starts++; return Spawn() }
	t.Cleanup(func() { StartHost = oldStart })
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()

	_, err := Connect(ctx)
	if err == nil || !strings.Contains(err.Error(), "1.0.0") || !strings.Contains(err.Error(), "2.0.0") {
		t.Fatalf("Connect = %v", err)
	}
	if starts < 2 {
		t.Fatalf("hôte lancé %d fois, attendu un second essai", starts)
	}
}

func TestSettingsCalls(t *testing.T) {
	isolate(t)
	t.Cleanup(func() { killHost(t) })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetEngine(ctx, "transmission"); err != nil {
		t.Fatal(err)
	}
	if st, err := c.SetupState(ctx); err != nil || st.Engine != "transmission" {
		t.Fatalf("moteur = %q (%v)", st.Engine, err)
	}
	if err := c.ClearOpenSubtitles(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.ClearAPIKey(ctx); err != nil {
		t.Fatal(err)
	}
	// The call reaches the host; cancelled at once, it downloads nothing.
	cctx, stop := context.WithCancel(ctx)
	stop()
	if err := c.ReinstallTools(cctx, nil); err == nil {
		t.Fatal("réinstallation annulée sans erreur")
	}
}

// Restart stops the host gracefully and starts a new one (engine switch).
func TestRestart(t *testing.T) {
	isolate(t)
	t.Cleanup(func() { killHost(t) })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pid := hostPID(t)
	if err := c.Restart(ctx); err != nil {
		t.Fatal(err)
	}
	if hostPID(t) == pid {
		t.Fatal("même hôte après Restart")
	}
	if err := c.Ping(ctx); err != nil {
		t.Fatalf("client après Restart: %v", err)
	}
}

// writeTorrent makes a .torrent of one video, with no year in its name:
// nothing to look up on the network.
func writeTorrent(t *testing.T, name string) (string, string) {
	t.Helper()
	info := metainfo.Info{Name: name, PieceLength: 16384, Files: []metainfo.FileInfo{{Length: 300 << 20, Path: []string{"clip.mp4"}}}}
	info.Pieces = make([]byte, 20*((300<<20)/16384))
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

func TestTorrentCalls(t *testing.T) {
	isolate(t)
	t.Cleanup(func() { killHost(t) })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p, h := writeTorrent(t, "Clip_Sans_Annee")
	prev, err := c.OpenTorrent(ctx, p)
	if err != nil || prev.Hash != h || prev.Name != "Clip_Sans_Annee" || len(prev.Videos) != 1 {
		t.Fatalf("OpenTorrent = %+v, %v", prev, err)
	}
	if got, err := c.TorrentPreview(ctx, h); err != nil || got.Hash != h {
		t.Fatalf("TorrentPreview = %+v, %v", got, err)
	}
	if err := c.CancelTorrent(ctx, h); err != nil {
		t.Fatal(err)
	}
	if _, err := c.TorrentPreview(ctx, h); err == nil {
		t.Fatal("aperçu d'une analyse annulée")
	}
	if _, err := c.OpenTorrent(ctx, p); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "films")
	j, err := c.StartTorrent(ctx, h, out, "")
	if err != nil || j.Hash != h || j.Name != "Clip Sans Annee" {
		t.Fatalf("StartTorrent = %+v, %v", j, err)
	}
	st, err := c.Status(ctx)
	if err != nil || len(st.Downloads) != 1 || st.Downloads[0].Job == nil {
		t.Fatalf("status = %+v, %v", st.Downloads, err)
	}
}

// AddMissing reaches the host's /missing-add, and carries its error.
func TestAddMissingCall(t *testing.T) {
	isolate(t)
	stop := serveHere(t)
	defer stop()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.AddMissing(ctx, "https://letterboxd.com/u/list/muets//inconnu", "ia:x")
	var e *Error
	if !errors.As(err, &e) || !strings.Contains(e.Msg, "Non téléchargés") {
		t.Fatalf("erreur = %#v", err)
	}
}
