package opensubtitles

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/abroudoux/todown/internal/secrets"
	"github.com/zalando/go-keyring"
)

func isolateNew(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("USERPROFILE", d)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(d, ".config"))
	t.Setenv("APPDATA", filepath.Join(d, "AppData"))
	keyring.MockInit()
	for _, k := range []string{"OPENSUBTITLES_API_KEY", "OPENSUBTITLES_USERNAME", "OPENSUBTITLES_PASSWORD"} {
		t.Setenv(k, "")
	}
	old := AppAPIKey
	t.Cleanup(func() { AppAPIKey = old })
	AppAPIKey = ""
}

func TestNewNoKey(t *testing.T) {
	isolateNew(t)
	if _, err := New(nil); !errors.Is(err, ErrNoAPIKey) {
		t.Fatalf("err = %v", err)
	}
}

func TestNewAppKeyWithSecretsAccount(t *testing.T) {
	isolateNew(t)
	AppAPIKey = "appkey"
	if err := secretsSet("u", "p"); err != nil {
		t.Fatal(err)
	}
	c, err := New(nil)
	if err != nil || c.APIKey != "appkey" || c.Username != "u" || c.Password != "p" {
		t.Fatalf("c = %+v err = %v", c, err)
	}
}

func TestNewEnvWins(t *testing.T) {
	isolateNew(t)
	AppAPIKey = "appkey"
	if err := secretsSet("u", "p"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENSUBTITLES_API_KEY", "envkey")
	t.Setenv("OPENSUBTITLES_USERNAME", "eu")
	t.Setenv("OPENSUBTITLES_PASSWORD", "ep")
	c, err := New(nil)
	if err != nil || c.APIKey != "envkey" || c.Username != "eu" || c.Password != "ep" {
		t.Fatalf("c = %+v err = %v", c, err)
	}
}

func secretsSet(u, p string) error { return secrets.SetOpenSubtitles(u, p) }

func TestHasAPIKey(t *testing.T) {
	isolateNew(t)
	if HasAPIKey() {
		t.Fatal("aucune clé attendue")
	}
	AppAPIKey = "app"
	if !HasAPIKey() {
		t.Fatal("clé de l'app ignorée")
	}
	AppAPIKey = ""
	t.Setenv("OPENSUBTITLES_API_KEY", "k")
	if !HasAPIKey() {
		t.Fatal("clé d'environnement ignorée")
	}
}

func TestStoredAPIKeyOverridesAppKey(t *testing.T) {
	isolateNew(t)
	AppAPIKey = "appkey"
	if err := secrets.SetAPIKey("perso"); err != nil {
		t.Fatal(err)
	}
	if !HasAPIKey() {
		t.Fatal("clé enregistrée ignorée")
	}
	c, err := New(nil)
	if err != nil || c.APIKey != "perso" {
		t.Fatalf("c = %+v err = %v", c, err)
	}
	t.Setenv("OPENSUBTITLES_API_KEY", "envkey")
	if c, err := New(nil); err != nil || c.APIKey != "envkey" {
		t.Fatalf("l'environnement doit gagner: %+v %v", c, err)
	}
	AppAPIKey = ""
	t.Setenv("OPENSUBTITLES_API_KEY", "")
	if !HasAPIKey() {
		t.Fatal("clé enregistrée seule ignorée")
	}
}
