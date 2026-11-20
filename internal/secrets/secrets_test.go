package secrets

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/abroudoux/todown/internal/paths"
	"github.com/zalando/go-keyring"
)

func isolate(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("USERPROFILE", d)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(d, ".config"))
	t.Setenv("APPDATA", filepath.Join(d, "AppData"))
}

func TestSecretsRoundTrip(t *testing.T) {
	isolate(t)
	keyring.MockInit()

	if u, p, err := OpenSubtitles(); err != nil || u != "" || p != "" {
		t.Fatalf("vide attendu, got %q %q %v", u, p, err)
	}
	if err := SetOpenSubtitles("alice", "s3cret"); err != nil {
		t.Fatal(err)
	}
	u, p, err := OpenSubtitles()
	if err != nil || u != "alice" || p != "s3cret" {
		t.Fatalf("got %q %q %v", u, p, err)
	}
	if Backend() != "keyring" {
		t.Fatalf("backend = %q", Backend())
	}
	if err := ClearOpenSubtitles(); err != nil {
		t.Fatal(err)
	}
	if u, p, err := OpenSubtitles(); err != nil || u != "" || p != "" {
		t.Fatalf("vide attendu après clear, got %q %q %v", u, p, err)
	}
}

func TestSecretsFallbackWhenKeyringUnavailable(t *testing.T) {
	isolate(t)
	keyring.MockInitWithError(errors.New("no dbus"))

	if err := SetOpenSubtitles("bob", "pw"); err != nil {
		t.Fatal(err)
	}
	if Backend() != "file" {
		t.Fatalf("backend = %q", Backend())
	}
	path := filepath.Join(paths.ConfigDir(), "secrets.json")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", fi.Mode().Perm())
	}
	u, p, err := OpenSubtitles()
	if err != nil || u != "bob" || p != "pw" {
		t.Fatalf("got %q %q %v", u, p, err)
	}
	if err := ClearOpenSubtitles(); err != nil {
		t.Fatal(err)
	}
	if u, p, _ := OpenSubtitles(); u != "" || p != "" {
		t.Fatalf("attendu vide, got %q %q", u, p)
	}
}
