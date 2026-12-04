package setup

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/opensubtitles"
	"github.com/abroudoux/todown/internal/paths"
	"github.com/abroudoux/todown/internal/secrets"
	"github.com/abroudoux/todown/internal/tools"
)

// isolate points every todown folder to temp folders, mocks the keyring and
// clears the OpenSubtitles environment.
func isolate(t *testing.T) (home string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("TODOWN_STATE_DIR", t.TempDir())
	for _, k := range []string{"OPENSUBTITLES_USERNAME", "OPENSUBTITLES_PASSWORD"} {
		t.Setenv(k, "")
	}
	old := opensubtitles.AppAPIKey
	opensubtitles.AppAPIKey = "cle-de-test"
	t.Cleanup(func() { opensubtitles.AppAPIKey = old })
	keyring.MockInit()
	return home
}

// fakeLogin serves /login with the given status.
func fakeLogin(t *testing.T, status int) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/login" || r.Header.Get("Api-Key") != "cle-de-test" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(status)
		if status == http.StatusOK {
			w.Write([]byte(`{"token":"t","base_url":"api.opensubtitles.com"}`))
		} else {
			w.Write([]byte(`{"message":"Error, invalid username/password combination"}`))
		}
	}))
	t.Cleanup(srv.Close)
	old := opensubtitles.BaseURL
	opensubtitles.BaseURL = srv.URL
	t.Cleanup(func() { opensubtitles.BaseURL = old })
}

func TestSetupStateFresh(t *testing.T) {
	home := isolate(t)
	s := State()
	if s.Done {
		t.Fatal("Done sur une installation neuve")
	}
	if s.OpenSubtitles != "missing" {
		t.Fatalf("OpenSubtitles = %q", s.OpenSubtitles)
	}
	if s.FilmsDir != filepath.Join(home, "films") || s.FilmsDirOK {
		t.Fatalf("FilmsDir = %q, ok = %v", s.FilmsDir, s.FilmsDirOK)
	}
	if len(s.Tools) != 2 || s.Tools[0].Name != "ffmpeg" || s.Tools[1].Name != "ffprobe" {
		t.Fatalf("Tools = %+v", s.Tools)
	}
}

func TestSetupOpenSubtitlesRejectsBadLogin(t *testing.T) {
	isolate(t)
	fakeLogin(t, http.StatusUnauthorized)
	err := SetOpenSubtitles("", "moi@example.com", "mauvais")
	if err == nil || !strings.Contains(err.Error(), "identifiant (pas l'email) ou mot de passe incorrect") {
		t.Fatalf("err = %v", err)
	}
	if u, p, _ := secrets.OpenSubtitles(); u != "" || p != "" {
		t.Fatalf("enregistré malgré le refus: %q %q", u, p)
	}
	if s := State(); s.OpenSubtitles != "missing" {
		t.Fatalf("OpenSubtitles = %q", s.OpenSubtitles)
	}
}

func TestSetupSkipThenConfigureLater(t *testing.T) {
	isolate(t)
	if err := SkipOpenSubtitles(); err != nil {
		t.Fatal(err)
	}
	if s := State(); s.OpenSubtitles != "skipped" {
		t.Fatalf("OpenSubtitles = %q après Passer", s.OpenSubtitles)
	}
	fakeLogin(t, http.StatusOK)
	if err := SetOpenSubtitles("", " moi ", "secret"); err != nil {
		t.Fatal(err)
	}
	if s := State(); s.OpenSubtitles != "configured" {
		t.Fatalf("OpenSubtitles = %q après configuration", s.OpenSubtitles)
	}
	if u, p, _ := secrets.OpenSubtitles(); u != "moi" || p != "secret" {
		t.Fatalf("compte = %q %q", u, p)
	}
	if config.Load().OpenSubtitlesSkipped {
		t.Fatal("« passé » doit être oublié une fois le compte configuré")
	}
}

func TestSetupOpenSubtitlesNeedsBoth(t *testing.T) {
	isolate(t)
	if err := SetOpenSubtitles("", "moi", " "); err == nil {
		t.Fatal("mot de passe vide accepté")
	}
}

func TestSetupOpenSubtitlesKeepsStoredPassword(t *testing.T) {
	isolate(t)
	fakeLogin(t, http.StatusOK)
	if err := SetOpenSubtitles("", "moi", "secret"); err != nil {
		t.Fatal(err)
	}
	// Settings: the password field stays empty (shown masked).
	if err := SetOpenSubtitles("", "moi", ""); err != nil {
		t.Fatalf("mot de passe enregistré non repris : %v", err)
	}
	if u, p, _ := secrets.OpenSubtitles(); u != "moi" || p != "secret" {
		t.Fatalf("compte = %q %q", u, p)
	}
	// Another account needs its own password.
	if err := SetOpenSubtitles("", "autre", ""); err == nil {
		t.Fatal("autre identifiant accepté sans mot de passe")
	}
}

func TestClearOpenSubtitles(t *testing.T) {
	isolate(t)
	fakeLogin(t, http.StatusOK)
	SetOpenSubtitles("", "moi", "secret")
	if err := ClearOpenSubtitles(); err != nil {
		t.Fatal(err)
	}
	if s := State(); s.OpenSubtitles != "missing" {
		t.Fatalf("OpenSubtitles = %q", s.OpenSubtitles)
	}
}

func TestPersonalAPIKey(t *testing.T) {
	isolate(t)
	if State().PersonalAPIKey {
		t.Fatal("aucune clé attendue")
	}
	if err := secrets.SetAPIKey("perso"); err != nil {
		t.Fatal(err)
	}
	if !State().PersonalAPIKey {
		t.Fatal("clé personnelle non signalée")
	}
	if err := ClearAPIKey(); err != nil {
		t.Fatal(err)
	}
	if State().PersonalAPIKey || secrets.APIKey() != "" {
		t.Fatal("clé non effacée")
	}
}

// Without a keyring the account lives in a file; the keyring error left by
// ClearOpenSubtitles once the file is gone is not a failure.
func TestClearOpenSubtitlesWithoutKeyring(t *testing.T) {
	isolate(t)
	keyring.MockInitWithError(errors.New("pas de dbus"))
	fakeLogin(t, http.StatusOK)
	if err := SetOpenSubtitles("", "moi", "secret"); err != nil {
		t.Fatal(err)
	}
	if secrets.Backend() != "file" {
		t.Fatal("le trousseau devrait être indisponible")
	}
	if err := ClearOpenSubtitles(); err != nil {
		t.Fatalf("err = %v", err)
	}
	if u, _, _ := secrets.OpenSubtitles(); u != "" {
		t.Fatal("compte encore présent")
	}
}

func TestSetFilmsDir(t *testing.T) {
	isolate(t)
	dir := filepath.Join(t.TempDir(), "Films")
	if err := SetFilmsDir(dir); err != nil {
		t.Fatal(err)
	}
	if s := State(); s.FilmsDir != dir || !s.FilmsDirOK {
		t.Fatalf("state = %+v", s)
	}
}

// fakeTools puts working ffmpeg/ffprobe scripts in todown's tools folder.
func fakeTools(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("scripts shell")
	}
	os.MkdirAll(paths.ToolsDir(), 0o755)
	for _, n := range []string{"ffmpeg", "ffprobe"} {
		os.WriteFile(filepath.Join(paths.ToolsDir(), n), []byte("#!/bin/sh\necho \""+n+" version 7.1\"\n"), 0o755)
	}
}

func TestFinishNeedsToolsAndFilmsDir(t *testing.T) {
	isolate(t)
	fakeTools(t)
	if err := Finish(); err == nil || !strings.Contains(err.Error(), "dossier des films") {
		t.Fatalf("Finish sans dossier des films: %v", err)
	}
	if err := SetFilmsDir(filepath.Join(t.TempDir(), "Films")); err != nil {
		t.Fatal(err)
	}
	if err := Finish(); err != nil {
		t.Fatal(err)
	}
	if s := State(); !s.Done || s.OpenSubtitles != "missing" {
		t.Fatalf("state = %+v (le compte OpenSubtitles est facultatif)", s)
	}
}

func TestFinishRefusesMissingTool(t *testing.T) {
	isolate(t)
	SetFilmsDir(filepath.Join(t.TempDir(), "Films"))
	old := checkAll
	t.Cleanup(func() { checkAll = old })
	checkAll = func() []tools.Check {
		return []tools.Check{{Name: "ffmpeg", Installed: true}, {Name: "ffprobe"}}
	}
	if err := Finish(); err == nil || !strings.Contains(err.Error(), "ffprobe") {
		t.Fatalf("err = %v", err)
	}
	if State().Done {
		t.Fatal("Done malgré un outil manquant")
	}
}

func TestInstallMissingInstallsOnlyMissing(t *testing.T) {
	isolate(t)
	oldC, oldM, oldI := checkAll, manifest, install
	t.Cleanup(func() { checkAll, manifest, install = oldC, oldM, oldI })
	checkAll = func() []tools.Check {
		return []tools.Check{{Name: "ffmpeg", Installed: true}, {Name: "ffprobe"}}
	}
	manifest = func(goos, goarch string) []tools.Tool {
		return []tools.Tool{{Name: "ffmpeg"}, {Name: "ffprobe"}}
	}
	var installed []string
	install = func(ctx context.Context, tl tools.Tool, progress func(done, total int64)) error {
		installed = append(installed, tl.Name)
		progress(5, 10)
		return nil
	}
	var seen []string
	err := InstallMissing(context.Background(), func(tool string, done, total int64) {
		seen = append(seen, tool)
	})
	if err != nil || len(installed) != 1 || installed[0] != "ffprobe" || len(seen) != 1 || seen[0] != "ffprobe" {
		t.Fatalf("err=%v installés=%v progression=%v", err, installed, seen)
	}

	manifest = func(goos, goarch string) []tools.Tool { return nil }
	if err := InstallMissing(context.Background(), nil); err == nil {
		t.Fatal("plateforme sans outils: erreur attendue")
	}
}

func TestSetupStateDefaultFilmsDir(t *testing.T) {
	isolate(t)
	t.Setenv("XDG_VIDEOS_DIR", "")
	want := filepath.Join(paths.VideosDir(), "todown")
	if got := State().DefaultFilmsDir; got != want {
		t.Fatalf("DefaultFilmsDir = %q, want %q", got, want)
	}
}

func TestSetupStateToolsInstallable(t *testing.T) {
	isolate(t)
	oldC, oldM := checkAll, manifest
	t.Cleanup(func() { checkAll, manifest = oldC, oldM })
	checkAll = func() []tools.Check {
		return []tools.Check{{Name: "ffmpeg"}, {Name: "ffprobe"}}
	}
	// ffmpeg is published (checksum known), ffprobe not yet.
	manifest = func(goos, goarch string) []tools.Tool {
		return []tools.Tool{{Name: "ffmpeg", SHA256: "ab"}, {Name: "ffprobe"}}
	}
	s := State()
	if !s.Tools[0].Installable || s.Tools[1].Installable {
		t.Fatalf("Tools = %+v", s.Tools)
	}
	manifest = func(goos, goarch string) []tools.Tool { return nil }
	for _, c := range State().Tools {
		if c.Installable {
			t.Fatalf("plateforme sans outils: %+v", c)
		}
	}
}

func TestSetupStateConfiguredFilmsDirMissing(t *testing.T) {
	home := isolate(t)
	// No folder chosen yet: nothing to report, the onboarding proposes one.
	if s := State(); s.FilmsDirError != "" {
		t.Fatalf("FilmsDirError = %q", s.FilmsDirError)
	}
	// A chosen folder on a disk now unplugged: reported, not replaced.
	gone := filepath.Join(home, "Volumes", "Disque", "films")
	c := config.Load()
	c.FilmsDir = gone
	if err := config.Save(c); err != nil {
		t.Fatal(err)
	}
	s := State()
	if s.FilmsDir != gone || s.FilmsDirOK || !strings.Contains(s.FilmsDirError, gone) {
		t.Fatalf("état: %+v", s)
	}
	if _, err := os.Stat(gone); !os.IsNotExist(err) {
		t.Fatal("State ne doit pas créer le dossier")
	}
}

func TestSetupStateAccountAndEngine(t *testing.T) {
	isolate(t)
	s := State()
	if s.OpenSubtitlesUser != "" || s.OpenSubtitlesStorage != "keyring" || s.Engine != config.EngineEmbedded {
		t.Fatalf("neuf: %+v", s)
	}
	fakeLogin(t, http.StatusOK)
	SetOpenSubtitles("", "moi", "secret")
	if s := State(); s.OpenSubtitlesUser != "moi" || s.OpenSubtitlesStorage != "keyring" {
		t.Fatalf("configuré: %+v", s)
	}
	t.Setenv("OPENSUBTITLES_USERNAME", "env") // ignored: the settings are the app's
	if s := State(); s.OpenSubtitlesUser != "moi" || s.OpenSubtitlesStorage != "keyring" {
		t.Fatalf("variable d'environnement: %+v", s)
	}
}

func TestSetEngine(t *testing.T) {
	isolate(t)
	if err := SetEngine("transmission"); err != nil {
		t.Fatal(err)
	}
	if config.Load().EngineName() != config.EngineTransmission || State().Engine != "transmission" {
		t.Fatal("moteur non enregistré")
	}
	if err := SetEngine("qbittorrent"); err == nil {
		t.Fatal("moteur inconnu accepté")
	}
	if config.Load().EngineName() != config.EngineTransmission {
		t.Fatal("moteur changé malgré le refus")
	}
}

func TestReinstallTools(t *testing.T) {
	isolate(t)
	oldM, oldI := manifest, install
	t.Cleanup(func() { manifest, install = oldM, oldI })
	// ffmpeg is published, ffprobe not yet: only ffmpeg is reinstalled,
	// even though both are installed.
	manifest = func(goos, goarch string) []tools.Tool {
		return []tools.Tool{{Name: "ffmpeg", SHA256: "ab"}, {Name: "ffprobe"}}
	}
	var installed []string
	install = func(ctx context.Context, tl tools.Tool, progress func(done, total int64)) error {
		installed = append(installed, tl.Name)
		progress(10, 10)
		return nil
	}
	var seen []string
	if err := ReinstallTools(context.Background(), func(tool string, done, total int64) { seen = append(seen, tool) }); err != nil {
		t.Fatal(err)
	}
	if strings.Join(installed, ",") != "ffmpeg" || strings.Join(seen, ",") != "ffmpeg" {
		t.Fatalf("installés=%v progression=%v", installed, seen)
	}
	manifest = func(goos, goarch string) []tools.Tool { return []tools.Tool{{Name: "ffmpeg"}} }
	if err := ReinstallTools(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "téléchargeable") {
		t.Fatalf("rien de publié: %v", err)
	}
}

// Without the app's key, the user enters theirs: checked with /login, then
// stored with the account.
func TestSetupOpenSubtitlesWithOwnAPIKey(t *testing.T) {
	isolate(t)
	t.Setenv("OPENSUBTITLES_API_KEY", "")
	old := opensubtitles.AppAPIKey
	opensubtitles.AppAPIKey = ""
	t.Cleanup(func() { opensubtitles.AppAPIKey = old })

	if s := State(); !s.AskAPIKey || s.HasAPIKey {
		t.Fatalf("AskAPIKey=%v HasAPIKey=%v sans clé", s.AskAPIKey, s.HasAPIKey)
	}
	if err := SetOpenSubtitles("", "moi", "secret"); err == nil || !strings.Contains(err.Error(), "clé API requise") {
		t.Fatalf("err = %v", err)
	}
	fakeLogin(t, http.StatusOK) // accepts the key "cle-de-test" only
	if err := SetOpenSubtitles("mauvaise", "moi", "secret"); err == nil {
		t.Fatal("clé refusée acceptée")
	}
	if secrets.HasAPIKey() {
		t.Fatal("clé enregistrée malgré le refus")
	}
	if err := SetOpenSubtitles(" cle-de-test ", "moi", "secret"); err != nil {
		t.Fatal(err)
	}
	if secrets.APIKey() != "cle-de-test" {
		t.Fatalf("clé = %q", secrets.APIKey())
	}
	if s := State(); s.OpenSubtitles != "configured" || !s.HasAPIKey {
		t.Fatalf("après configuration: %+v", s)
	}
	// Changing the account later keeps the stored key.
	if err := SetOpenSubtitles("", "moi", "secret"); err != nil {
		t.Fatal(err)
	}
}
