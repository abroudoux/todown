package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// isolate points HOME, XDG and the state folder to temp folders.
func isolate(t *testing.T) (home, state string) {
	t.Helper()
	home = t.TempDir()
	state = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".state"))
	t.Setenv("TODOWN_STATE_DIR", state)
	return home, state
}

func TestValidateFilmsDir(t *testing.T) {
	home, _ := isolate(t)

	t.Run("inscriptible", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "films")
		got, err := ValidateFilmsDir(dir)
		if err != nil || got != dir {
			t.Fatalf("got %q, %v", got, err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".todown-write-test")); err == nil {
			t.Fatal("fichier témoin laissé")
		}
	})

	t.Run("pas inscriptible", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("permissions POSIX")
		}
		dir := t.TempDir()
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		_, err := ValidateFilmsDir(dir)
		if err == nil || !strings.Contains(err.Error(), "pas inscriptible") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("tilde", func(t *testing.T) {
		got, err := ValidateFilmsDir("~")
		if err != nil || got != home {
			t.Fatalf("got %q, %v (home %q)", got, err, home)
		}
	})

	t.Run("vide", func(t *testing.T) {
		_, err := ValidateFilmsDir("  ")
		if err == nil || !strings.Contains(err.Error(), "dossier vide") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestSetFilmsDirValide(t *testing.T) {
	isolate(t)
	dir := filepath.Join(t.TempDir(), "mes films")
	if err := SetFilmsDir(dir); err != nil {
		t.Fatal(err)
	}
	if FilmsDir() != dir || !FilmsDirAvailable() {
		t.Fatalf("FilmsDir = %q", FilmsDir())
	}
	if SetFilmsDir("") == nil {
		t.Fatal("dossier vide accepté")
	}
}

func TestFilmsDirAvailable(t *testing.T) {
	home, _ := isolate(t)
	if FilmsDirAvailable() {
		t.Fatal("~/films n'existe pas encore")
	}
	if _, err := os.Stat(filepath.Join(home, "films")); err == nil {
		t.Fatal("FilmsDirAvailable ne doit pas créer le dossier")
	}
	if err := os.Mkdir(filepath.Join(home, "films"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !FilmsDirAvailable() {
		t.Fatal("~/films existe")
	}
}

func TestSaveLoadEtOnboarding(t *testing.T) {
	isolate(t)
	if c := Load(); c.SetupDone || c.EngineName() != "embedded" {
		t.Fatalf("défauts: %+v", c)
	}
	if err := Save(Config{FilmsDir: "/x", SetupDone: true, Engine: "transmission"}); err != nil {
		t.Fatal(err)
	}
	c := Load()
	if !c.SetupDone || c.Engine != "transmission" || c.FilmsDir != "/x" {
		t.Fatalf("relu: %+v", c)
	}
	if _, err := os.Stat(path()); err != nil {
		t.Fatal(err)
	}
}

func TestChargementAncienEmplacement(t *testing.T) {
	_, state := isolate(t)
	if err := os.WriteFile(filepath.Join(state, "config.json"), []byte(`{"films_dir":"/vieux"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := Load().FilmsDir; got != "/vieux" {
		t.Fatalf("ancien config non lu: %q", got)
	}
	if err := Save(Config{FilmsDir: "/neuf"}); err != nil {
		t.Fatal(err)
	}
	if got := Load().FilmsDir; got != "/neuf" {
		t.Fatalf("nouveau config ignoré: %q", got)
	}
}
