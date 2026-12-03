package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/abroudoux/todown/internal/update"
	"github.com/abroudoux/todown/internal/version"
)

// isolateHome points every state and config folder to a temporary one: the
// skipped version is saved in the config.
func isolateHome(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(d, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(d, "state"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(d, "data"))
	t.Setenv("APPDATA", d)
	t.Setenv("LOCALAPPDATA", d)
	t.Setenv("TODOWN_STATE_DIR", filepath.Join(d, "todown-state"))
	return d
}

func withVersion(t *testing.T, v string) {
	t.Helper()
	old := version.Version
	version.Version = v
	t.Cleanup(func() { version.Version = old })
}

// releaseServer serves a GitHub "latest release" (status, tag) with the
// asset of this system and its SHA256SUMS; it counts the API requests.
func releaseServer(t *testing.T, status int, tag string) *atomic.Int32 {
	t.Helper()
	name := update.AssetName(runtime.GOOS, runtime.GOARCH)
	if name == "" {
		t.Skip("no release file for this system")
	}
	content := []byte("nouvelle version")
	h := sha256.Sum256(content)
	var calls atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			calls.Add(1)
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": tag, "body": "- Mises à jour\n- Désinstallation", "html_url": srv.URL + "/page",
				"assets": []map[string]any{
					{"name": name, "browser_download_url": srv.URL + "/" + name, "size": len(content)},
					{"name": "SHA256SUMS", "browser_download_url": srv.URL + "/SHA256SUMS", "size": 90},
				},
			})
		case "/" + name:
			_, _ = w.Write(content)
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(hex.EncodeToString(h[:]) + "  " + name + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	old := update.APIURL
	update.APIURL = srv.URL + "/latest"
	t.Cleanup(func() { update.APIURL = old })
	return &calls
}

type fakeUpdateApp struct {
	events []string
	opened []string
	shown  int
	quits  int
}

func newTestUpdates(t *testing.T, a *fakeUpdateApp) *Updates {
	t.Helper()
	u := NewUpdates(
		func(name string, _ any) { a.events = append(a.events, name) },
		func(path string) error { a.opened = append(a.opened, path); return nil },
		func() { a.shown++ },
		func() { a.quits++ },
	)
	u.exe = filepath.Join(t.TempDir(), "todown")
	return u
}

func TestCheckOffersNewerRelease(t *testing.T) {
	isolateHome(t)
	withVersion(t, "0.1.0")
	releaseServer(t, 200, "v0.2.0")
	u := newTestUpdates(t, &fakeUpdateApp{})
	o, err := u.Check(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if o == nil || o.Version != "0.2.0" || o.Title != "todown 0.2.0 est disponible" || o.Notes == "" {
		t.Fatalf("offer = %+v", o)
	}
}

func TestCheckAutoIsSilentOnError(t *testing.T) {
	isolateHome(t)
	withVersion(t, "0.1.0")
	releaseServer(t, 403, "v0.2.0")
	u := newTestUpdates(t, &fakeUpdateApp{})
	if o, err := u.Check(context.Background(), false); o != nil || err != nil {
		t.Fatalf("auto: %+v, %v", o, err)
	}
	if o, err := u.Check(context.Background(), true); o != nil || err == nil {
		t.Fatalf("manual: %+v, %v", o, err)
	}
}

func TestLaterHidesVersionFromAutoCheck(t *testing.T) {
	isolateHome(t)
	withVersion(t, "0.1.0")
	releaseServer(t, 200, "v0.2.0")
	u := newTestUpdates(t, &fakeUpdateApp{})
	if err := u.Later("0.2.0"); err != nil {
		t.Fatal(err)
	}
	if o, err := u.Check(context.Background(), false); o != nil || err != nil {
		t.Fatalf("auto: %+v, %v", o, err)
	}
	o, err := u.Check(context.Background(), true)
	if err != nil || o == nil || o.Version != "0.2.0" {
		t.Fatalf("manual: %+v, %v", o, err)
	}
}

func TestDevBuildNeverChecks(t *testing.T) {
	isolateHome(t)
	withVersion(t, "0.1.0-dev.1")
	calls := releaseServer(t, 200, "v0.2.0")
	u := newTestUpdates(t, &fakeUpdateApp{})
	for _, manual := range []bool{false, true} {
		if o, err := u.Check(context.Background(), manual); o != nil || err != nil {
			t.Fatalf("manual=%v: %+v, %v", manual, o, err)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("%d requests", n)
	}
}

func TestManualCheckPresentsOfferInMainWindow(t *testing.T) {
	isolateHome(t)
	withVersion(t, "0.1.0")
	releaseServer(t, 200, "v0.2.0")
	a := &fakeUpdateApp{}
	u := newTestUpdates(t, a)
	if _, err := u.Check(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if a.shown != 1 || len(a.events) != 1 || a.events[0] != UpdateOfferEvent {
		t.Fatalf("shown %d, events %v", a.shown, a.events)
	}
	// The automatic check only emits the offer.
	a2 := &fakeUpdateApp{}
	u2 := newTestUpdates(t, a2)
	u2.check(context.Background())
	if a2.shown != 0 || len(a2.events) != 1 || a2.events[0] != UpdateOfferEvent {
		t.Fatalf("auto: shown %d, events %v", a2.shown, a2.events)
	}
}

func TestInstallRelaunchesThenQuits(t *testing.T) {
	isolateHome(t)
	withVersion(t, "0.1.0")
	releaseServer(t, 200, "v0.2.0")
	a := &fakeUpdateApp{}
	u := newTestUpdates(t, a)
	var installed string
	relaunched := false
	u.install = func(downloaded, exe string) (func() error, error) {
		b, err := os.ReadFile(downloaded)
		if err != nil || string(b) != "nouvelle version" || exe != u.exe {
			t.Errorf("install(%s, %s): %q %v", downloaded, exe, b, err)
		}
		installed = downloaded
		return func() error {
			if a.quits != 0 {
				t.Error("quit before relaunch")
			}
			relaunched = true
			return nil
		}, nil
	}
	if _, err := u.Check(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if err := u.Install(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !relaunched || a.quits != 1 {
		t.Fatalf("relaunched %v, quits %d", relaunched, a.quits)
	}
	if _, err := os.Stat(filepath.Dir(installed)); !os.IsNotExist(err) {
		t.Fatalf("download folder left behind: %v", err)
	}
	progress := 0
	for _, e := range a.events {
		if e == UpdateProgressEvent {
			progress++
		}
	}
	if progress == 0 {
		t.Fatalf("no progress: %v", a.events)
	}
}

func TestInstallNotWritableOpensDownload(t *testing.T) {
	isolateHome(t)
	withVersion(t, "0.1.0")
	releaseServer(t, 200, "v0.2.0")
	a := &fakeUpdateApp{}
	u := newTestUpdates(t, a)
	u.install = func(string, string) (func() error, error) { return nil, update.ErrNotWritable }
	if _, err := u.Check(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	err := u.Install(context.Background())
	want := "Le dossier de todown n'est pas modifiable : le fichier est ouvert, glisse todown dans Applications."
	if runtime.GOOS != "darwin" {
		want = "Le dossier de todown n'est pas modifiable : la nouvelle version est dans le dossier ouvert, remplace todown par celle-ci."
	}
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
	if len(a.opened) != 1 || a.quits != 0 {
		t.Fatalf("opened %v, quits %d", a.opened, a.quits)
	}
	if _, err := os.Stat(a.opened[0]); err != nil {
		t.Fatalf("opened file missing: %v", err)
	}
}

func TestInstallWithoutOfferFails(t *testing.T) {
	isolateHome(t)
	a := &fakeUpdateApp{}
	u := newTestUpdates(t, a)
	u.install = func(string, string) (func() error, error) { return nil, errors.New("unexpected") }
	if err := u.Install(context.Background()); err == nil || a.quits != 0 {
		t.Fatalf("err %v, quits %d", err, a.quits)
	}
}

func TestPendingKeepsAutomaticOfferUntilLater(t *testing.T) {
	isolateHome(t)
	withVersion(t, "0.1.0")
	releaseServer(t, 200, "v0.2.0")
	u := newTestUpdates(t, &fakeUpdateApp{})
	if p := u.Pending(); p != nil {
		t.Fatalf("before any check: %+v", p)
	}
	u.check(context.Background())
	if p := u.Pending(); p == nil || p.Version != "0.2.0" || p.Title != "todown 0.2.0 est disponible" {
		t.Fatalf("after the check: %+v", p)
	}
	if err := u.Later("0.2.0"); err != nil {
		t.Fatal(err)
	}
	if p := u.Pending(); p != nil {
		t.Fatalf("after Later: %+v", p)
	}
}

func TestInstallRefusesSecondCall(t *testing.T) {
	isolateHome(t)
	withVersion(t, "0.1.0")
	releaseServer(t, 200, "v0.2.0")
	a := &fakeUpdateApp{}
	u := newTestUpdates(t, a)
	if _, err := u.Check(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	u.install = func(string, string) (func() error, error) {
		close(entered)
		<-release
		return func() error { return nil }, nil
	}
	done := make(chan error)
	go func() { done <- u.Install(context.Background()) }()
	<-entered
	if err := u.Install(context.Background()); err == nil || err.Error() != "mise à jour déjà en cours" {
		t.Fatalf("second call: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if a.quits != 1 {
		t.Fatalf("quits %d", a.quits)
	}
}
