package tools

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/abroudoux/todown/internal/paths"
	"github.com/ulikunitz/xz"
)

// isolate points every per-OS data dir to a temp folder and empties PATH.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("APPDATA", filepath.Join(home, "appdata"))
	t.Setenv("TODOWN_STATE_DIR", filepath.Join(home, "state"))
	t.Setenv("PATH", t.TempDir())
	old := brewDirs
	brewDirs = nil
	t.Cleanup(func() { brewDirs = old })
	return home
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func makeTarXz(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	xw, err := xz.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(xw)
	for name, body := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	tw.Close()
	xw.Close()
	return buf.Bytes()
}

func makeZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	return buf.Bytes()
}

func serve(t *testing.T, body []byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func leftovers(t *testing.T) []string {
	t.Helper()
	entries, _ := os.ReadDir(paths.ToolsDir())
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func binName(n string) string {
	if runtime.GOOS == "windows" {
		return n + ".exe"
	}
	return n
}

func TestInstallOK(t *testing.T) {
	isolate(t)
	archive := makeTarXz(t, map[string]string{"ffmpeg": "FAKE-BIN", "README": "x"})
	srv := serve(t, archive)

	var lastDone, lastTotal int64
	err := Install(context.Background(), Tool{Name: "ffmpeg", URL: srv.URL + "/a.tar.xz", SHA256: sum(archive), Bin: "ffmpeg"},
		func(done, total int64) { lastDone, lastTotal = done, total })
	if err != nil {
		t.Fatal(err)
	}
	p, err := Path("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(p) != paths.ToolsDir() || filepath.Base(p) != binName("ffmpeg") {
		t.Fatalf("chemin inattendu: %s", p)
	}
	got, _ := os.ReadFile(p)
	if string(got) != "FAKE-BIN" {
		t.Fatalf("contenu: %q", got)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(p); st.Mode().Perm() != 0o755 {
			t.Fatalf("mode: %v", st.Mode())
		}
	}
	if lastDone != int64(len(archive)) || lastTotal != int64(len(archive)) {
		t.Fatalf("progress: %d/%d, attendu %d", lastDone, lastTotal, len(archive))
	}
	if n := leftovers(t); len(n) != 1 {
		t.Fatalf("fichiers résiduels: %v", n)
	}
}

func TestInstallZip(t *testing.T) {
	isolate(t)
	archive := makeZip(t, map[string]string{"ffprobe.exe": "FAKE-ZIP"})
	srv := serve(t, archive)
	if err := Install(context.Background(), Tool{Name: "ffprobe", URL: srv.URL + "/a.zip", SHA256: sum(archive), Bin: "ffprobe.exe"}, nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(paths.ToolsDir(), binName("ffprobe")))
	if err != nil || string(got) != "FAKE-ZIP" {
		t.Fatalf("%v %q", err, got)
	}
}

func TestInstallRejectsBadChecksum(t *testing.T) {
	isolate(t)
	archive := makeTarXz(t, map[string]string{"ffmpeg": "FAKE"})
	srv := serve(t, archive)
	err := Install(context.Background(), Tool{Name: "ffmpeg", URL: srv.URL + "/a.tar.xz", SHA256: sum([]byte("autre")), Bin: "ffmpeg"}, nil)
	if err == nil || !strings.Contains(err.Error(), "empreinte") {
		t.Fatalf("erreur attendue sur l'empreinte, obtenu: %v", err)
	}
	if n := leftovers(t); len(n) != 0 {
		t.Fatalf("fichiers résiduels: %v", n)
	}
}

func TestInstallRefusesEmptySHA(t *testing.T) {
	isolate(t)
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer srv.Close()
	err := Install(context.Background(), Tool{Name: "ffmpeg", URL: srv.URL, Bin: "ffmpeg"}, nil)
	if err == nil || !strings.Contains(err.Error(), "outil non disponible pour cette plateforme") {
		t.Fatalf("erreur: %v", err)
	}
	if hit {
		t.Fatal("téléchargement tenté")
	}
	if n := leftovers(t); len(n) != 0 {
		t.Fatalf("fichiers résiduels: %v", n)
	}
}

func TestInstallHTTPError(t *testing.T) {
	isolate(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	err := Install(context.Background(), Tool{Name: "ffmpeg", URL: srv.URL, SHA256: "ab", Bin: "ffmpeg"}, nil)
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("erreur: %v", err)
	}
	if n := leftovers(t); len(n) != 0 {
		t.Fatalf("fichiers résiduels: %v", n)
	}
}

func TestInstallInterruptedLeavesNothing(t *testing.T) {
	isolate(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000000")
		w.Write(bytes.Repeat([]byte("x"), 1000))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := Install(ctx, Tool{Name: "ffmpeg", URL: srv.URL, SHA256: "ab", Bin: "ffmpeg"}, func(done, total int64) {
		if done > 0 {
			cancel()
		}
	})
	if err == nil {
		t.Fatal("erreur attendue")
	}
	if n := leftovers(t); len(n) != 0 {
		t.Fatalf("fichiers résiduels: %v", n)
	}
}

func TestInstallMissingBinInArchive(t *testing.T) {
	isolate(t)
	archive := makeTarXz(t, map[string]string{"autre": "x"})
	srv := serve(t, archive)
	err := Install(context.Background(), Tool{Name: "ffmpeg", URL: srv.URL + "/a.tar.xz", SHA256: sum(archive), Bin: "ffmpeg"}, nil)
	if err == nil {
		t.Fatal("erreur attendue")
	}
	if n := leftovers(t); len(n) != 0 {
		t.Fatalf("fichiers résiduels: %v", n)
	}
}

func TestInstallRejectsPathTraversal(t *testing.T) {
	isolate(t)
	archive := makeTarXz(t, map[string]string{"../ffmpeg": "x"})
	srv := serve(t, archive)
	err := Install(context.Background(), Tool{Name: "ffmpeg", URL: srv.URL + "/a.tar.xz", SHA256: sum(archive), Bin: "../ffmpeg"}, nil)
	if err == nil {
		t.Fatal("erreur attendue")
	}
	if n := leftovers(t); len(n) != 0 {
		t.Fatalf("fichiers résiduels: %v", n)
	}
}

func fakeScript(t *testing.T, dir, name, version string) string {
	t.Helper()
	os.MkdirAll(dir, 0o755)
	p := filepath.Join(dir, name)
	body := "#!/bin/sh\necho \"" + name + " version " + version + " Copyright\"\n"
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCheckAllPrefersToolsDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("scripts shell")
	}
	isolate(t)
	pathDir := t.TempDir()
	t.Setenv("PATH", pathDir)
	fakeScript(t, pathDir, "ffmpeg", "6.0")
	want := fakeScript(t, paths.ToolsDir(), "ffmpeg", "7.1")

	var ff Check
	for _, c := range CheckAll() {
		if c.Name == "ffmpeg" {
			ff = c
		}
	}
	if !ff.Installed || ff.Path != want || ff.Version != "7.1" {
		t.Fatalf("%+v, attendu %s", ff, want)
	}
	if p, err := Path("ffmpeg"); err != nil || p != want {
		t.Fatalf("Path: %q %v", p, err)
	}
}

func TestCheckAllFallsBackToPATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("scripts shell")
	}
	isolate(t)
	pathDir := t.TempDir()
	t.Setenv("PATH", pathDir)
	want := fakeScript(t, pathDir, "ffprobe", "6.0")
	for _, c := range CheckAll() {
		if c.Name == "ffprobe" && (!c.Installed || c.Path != want) {
			t.Fatalf("%+v", c)
		}
	}
}

func TestPathMissing(t *testing.T) {
	isolate(t)
	_, err := Path("ffmpeg")
	if err == nil || !strings.Contains(err.Error(), "introuvable") {
		t.Fatalf("erreur: %v", err)
	}
}

func TestManifest(t *testing.T) {
	m := Manifest("windows", "amd64")
	if len(m) != 2 || m[0].Name != "ffmpeg" || m[1].Name != "ffprobe" {
		t.Fatalf("%+v", m)
	}
	if m[0].Bin != "ffmpeg.exe" || !strings.HasSuffix(m[0].URL, "/tools-ffmpeg-7.1/ffmpeg-7.1-windows-amd64.zip") {
		t.Fatalf("%+v", m[0])
	}
	l := Manifest("linux", "arm64")
	if l[1].Bin != "ffprobe" || !strings.HasSuffix(l[1].URL, "ffprobe-7.1-linux-arm64.tar.xz") {
		t.Fatalf("%+v", l[1])
	}
	if Manifest("plan9", "mips") != nil {
		t.Fatal("nil attendu")
	}
}

func TestManifestCoversPlatforms(t *testing.T) {
	platforms := []struct{ goos, goarch string }{
		{"darwin", "arm64"}, {"darwin", "amd64"}, {"windows", "amd64"},
		{"linux", "amd64"}, {"linux", "arm64"},
	}
	hex64 := regexp.MustCompile(`^[0-9a-f]{64}$`)
	missing := 0
	for _, p := range platforms {
		m := Manifest(p.goos, p.goarch)
		if len(m) != 2 || m[0].Name != "ffmpeg" || m[1].Name != "ffprobe" {
			t.Fatalf("%s/%s : ffmpeg et ffprobe attendus, obtenu %+v", p.goos, p.goarch, m)
		}
		ext, exe := "tar.xz", ""
		if p.goos == "windows" {
			ext, exe = "zip", ".exe"
		}
		for _, tool := range m {
			wantURL := "https://github.com/abroudoux/todown/releases/download/tools-ffmpeg-7.1/" +
				tool.Name + "-7.1-" + p.goos + "-" + p.goarch + "." + ext
			if tool.URL != wantURL {
				t.Errorf("%s/%s %s : URL %q, attendu %q", p.goos, p.goarch, tool.Name, tool.URL, wantURL)
			}
			if tool.Bin != tool.Name+exe {
				t.Errorf("%s/%s %s : Bin %q", p.goos, p.goarch, tool.Name, tool.Bin)
			}
			if tool.SHA256 == "" {
				missing++
			} else if !hex64.MatchString(tool.SHA256) {
				t.Errorf("%s/%s %s : empreinte invalide %q", p.goos, p.goarch, tool.Name, tool.SHA256)
			}
		}
	}
	if missing > 0 {
		t.Skip("empreintes SHA-256 pas encore publiées : lance `go run ./scripts/update-manifest SHA256SUMS` après la release tools-ffmpeg-7.1")
	}
}

func TestInstallOffline(t *testing.T) {
	isolate(t)
	// A closed port: the connection is refused, as without a network.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + l.Addr().String() + "/ffmpeg.tar.xz"
	l.Close()
	err = Install(context.Background(), Tool{Name: "ffmpeg", URL: url, SHA256: "ab", Bin: "ffmpeg"}, nil)
	if err == nil || !strings.Contains(err.Error(), OfflineMsg) {
		t.Fatalf("erreur: %v", err)
	}
}

func TestInstallResetIsNotOffline(t *testing.T) {
	isolate(t)
	// The server is reached, then resets the connection: a network error,
	// but not "no connection".
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.(*net.TCPConn).SetLinger(0) // RST instead of FIN
		conn.Close()
	}))
	defer srv.Close()
	err := Install(context.Background(), Tool{Name: "ffmpeg", URL: srv.URL, SHA256: "ab", Bin: "ffmpeg"}, nil)
	if err == nil || strings.Contains(err.Error(), OfflineMsg) {
		t.Fatalf("erreur: %v", err)
	}
}
