package uninstall

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/paths"
	"github.com/abroudoux/todown/internal/secrets"
	"github.com/zalando/go-keyring"
)

// isolate moves every folder todown uses under a temporary HOME and replaces
// the keyring and the system commands with fakes.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	t.Setenv("TODOWN_STATE_DIR", filepath.Join(home, "state"))
	t.Setenv("TODOWN_DOWNLOAD_DIR", "")
	keyring.MockInit()

	oldCtl, oldReg, oldUnreg := launchctl, linksRegistered, unregisterLinks
	launchctl = func(...string) error { return nil }
	linksRegistered = func() string { return "" }
	unregisterLinks = func() error { return nil }
	t.Cleanup(func() { launchctl, linksRegistered, unregisterLinks = oldCtl, oldReg, oldUnreg })
	return home
}

func labels(items []Item) map[string]bool {
	m := map[string]bool{}
	for _, it := range items {
		m[it.Label] = true
	}
	return m
}

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fakeExe(t *testing.T, home string) string {
	exe := filepath.Join(home, "bin", "todown")
	touch(t, exe)
	return exe
}

func TestPlanListsOnlyWhatExists(t *testing.T) {
	home := isolate(t)
	exe := fakeExe(t, home)

	got := Plan(exe)
	if len(got) != 1 || got[0].Label != "L'app todown" {
		t.Fatalf("Plan sur HOME vide = %+v, attendu l'app seule", got)
	}

	if err := os.MkdirAll(paths.ConfigDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	touch(t, filepath.Join(paths.ToolsDir(), "ffmpeg"))
	l := labels(Plan(exe))
	for _, want := range []string{"L'app todown", "Réglages, état et journal", "ffmpeg et ffprobe téléchargés"} {
		if !l[want] {
			t.Errorf("Plan ne liste pas %q : %v", want, l)
		}
	}
	if l["Identifiants OpenSubtitles et Transmission"] || l["La commande todown (~/.local/bin/todown)"] {
		t.Errorf("Plan liste un élément absent : %v", l)
	}
}

func TestRunRemovesEverythingListed(t *testing.T) {
	home := isolate(t)
	exe := fakeExe(t, home)
	touch(t, filepath.Join(paths.ConfigDir(), "config.json"))
	touch(t, filepath.Join(paths.StateDir(), "jobs.json"))
	touch(t, filepath.Join(paths.ToolsDir(), "ffmpeg"))
	link := filepath.Join(home, ".local", "bin", "todown")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, link); err != nil {
		t.Fatal(err)
	}
	if err := secrets.SetAPIKey("x"); err != nil {
		t.Fatal(err)
	}
	l := labels(Plan(exe))
	for _, want := range []string{"La commande todown (~/.local/bin/todown)", "Identifiants OpenSubtitles et Transmission"} {
		if !l[want] {
			t.Errorf("Plan ne liste pas %q : %v", want, l)
		}
	}

	if errs := Run(exe); len(errs) != 0 {
		t.Fatalf("Run : %v", errs)
	}
	for _, p := range []string{paths.ConfigDir(), paths.DataDir(), paths.StateDir(), paths.ToolsDir(), link, exe} {
		if exists(p) {
			t.Errorf("%s existe encore", p)
		}
	}
	if secrets.HasAPIKey() {
		t.Error("la clé API est encore enregistrée")
	}
}

func TestRunKeepsFilms(t *testing.T) {
	home := isolate(t)
	exe := fakeExe(t, home)
	films := filepath.Join(home, "films")
	if config.FilmsDir() != films {
		t.Fatalf("FilmsDir = %s", config.FilmsDir())
	}
	touch(t, filepath.Join(films, "A.mkv"))
	touch(t, filepath.Join(films, "B.mkv")) // name taken: the rescued one becomes "B (2).mkv"
	touch(t, filepath.Join(paths.DataDir(), "downloads", "x", "B.mkv"))
	touch(t, filepath.Join(paths.StateDir(), "C.MKV"))

	if errs := Run(exe); len(errs) != 0 {
		t.Fatalf("Run : %v", errs)
	}
	for _, name := range []string{"A.mkv", "B.mkv", "B (2).mkv", "C.MKV"} {
		if !exists(filepath.Join(films, name)) {
			t.Errorf("%s manque dans les films", name)
		}
	}
	if exists(paths.DataDir()) {
		t.Error("le dossier de données existe encore")
	}
}

func TestRunKeepsFilmsDirInsideRemovedFolder(t *testing.T) {
	home := isolate(t)
	exe := fakeExe(t, home)
	films := filepath.Join(paths.StateDir(), "films")
	touch(t, filepath.Join(films, "A.mkv"))
	if err := config.SetFilmsDir(films); err != nil {
		t.Fatal(err)
	}
	touch(t, filepath.Join(paths.StateDir(), "jobs.json"))

	if errs := Run(exe); len(errs) != 0 {
		t.Fatalf("Run : %v", errs)
	}
	if !exists(filepath.Join(films, "A.mkv")) {
		t.Error("un film du dossier des films a disparu")
	}
	if exists(filepath.Join(paths.StateDir(), "jobs.json")) {
		t.Error("l'état n'a pas été retiré")
	}
}

func TestRunKeepsForeignCommandLink(t *testing.T) {
	home := isolate(t)
	exe := fakeExe(t, home)
	other := filepath.Join(home, "other", "todown")
	touch(t, other)
	link := filepath.Join(home, ".local", "bin", "todown")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	if labels(Plan(exe))["La commande todown (~/.local/bin/todown)"] {
		t.Error("Plan liste une commande qui n'est pas la sienne")
	}
	if errs := Run(exe); len(errs) != 0 {
		t.Fatalf("Run : %v", errs)
	}
	if !exists(link) || !exists(other) {
		t.Error("la commande d'un autre todown a été retirée")
	}
}

func TestRunContinuesAfterError(t *testing.T) {
	home := isolate(t)
	exe := fakeExe(t, home)
	unregisterLinks = func() error { return os.ErrPermission }
	touch(t, filepath.Join(paths.ConfigDir(), "config.json"))

	errs := Run(exe)
	if len(errs) != 1 {
		t.Fatalf("Run = %v, attendu une erreur", errs)
	}
	if exists(paths.ConfigDir()) || exists(exe) {
		t.Error("Run s'est arrêté à la première erreur")
	}
}
