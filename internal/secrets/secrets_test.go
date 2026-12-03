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
	// The keyring is broken: Clear reports it, but the file is gone.
	if err := ClearOpenSubtitles(); err == nil {
		t.Fatal("erreur du trousseau attendue")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("fichier non supprimé: %v", err)
	}
	if u, p, _ := OpenSubtitles(); u != "" || p != "" {
		t.Fatalf("attendu vide, got %q %q", u, p)
	}
}

func TestSetRollsBackKeyringOnPartialFailure(t *testing.T) {
	isolate(t)
	keyring.MockInit()
	if err := keyring.Set(service, userKey, "old"); err != nil {
		t.Fatal(err)
	}
	if err := keyring.Set(service, passKey, "oldpw"); err != nil {
		t.Fatal(err)
	}
	orig := kSet
	t.Cleanup(func() { kSet = orig })
	kSet = func(svc, k, v string) error {
		if k == passKey {
			return errors.New("denied")
		}
		return orig(svc, k, v)
	}
	if err := SetOpenSubtitles("new", "newpw"); err != nil {
		t.Fatal(err)
	}
	u, p, err := OpenSubtitles()
	if err != nil || u != "new" || p != "newpw" {
		t.Fatalf("got %q %q %v", u, p, err)
	}
}

func TestClearReturnsKeyringFailure(t *testing.T) {
	isolate(t)
	keyring.MockInit()
	if err := SetOpenSubtitles("a", "b"); err != nil {
		t.Fatal(err)
	}
	orig := kDelete
	t.Cleanup(func() { kDelete = orig })
	kDelete = func(svc, k string) error { return errors.New("locked") }
	if err := ClearOpenSubtitles(); err == nil {
		t.Fatal("erreur attendue")
	}
	kDelete = orig
	// ErrNotFound alone is not an error.
	if err := ClearOpenSubtitles(); err != nil {
		t.Fatal(err)
	}
	if err := ClearOpenSubtitles(); err != nil {
		t.Fatalf("second clear: %v", err)
	}
}

func TestHasOpenSubtitles(t *testing.T) {
	isolate(t)
	keyring.MockInit()
	if HasOpenSubtitles() {
		t.Fatal("aucun compte attendu")
	}
	if err := SetOpenSubtitles("moi", "pw"); err != nil {
		t.Fatal(err)
	}
	if !HasOpenSubtitles() {
		t.Fatal("compte du trousseau non vu")
	}
	ClearOpenSubtitles()
	keyring.MockInitWithError(errors.New("no dbus"))
	SetOpenSubtitles("moi", "pw")
	if !HasOpenSubtitles() {
		t.Fatal("compte du fichier non vu")
	}
}

func TestAccount(t *testing.T) {
	isolate(t)
	keyring.MockInit()
	if u, where := Account(); u != "" || where != "keyring" {
		t.Fatalf("vide: %q %q", u, where)
	}
	SetOpenSubtitles("alice", "pw")
	if u, where := Account(); u != "alice" || where != "keyring" {
		t.Fatalf("trousseau: %q %q", u, where)
	}

	isolate(t)
	keyring.MockInitWithError(errors.New("no dbus"))
	if _, where := Account(); where != "file" {
		t.Fatalf("sans trousseau: %q", where)
	}
	SetOpenSubtitles("bob", "pw")
	if u, where := Account(); u != "bob" || where != "file" {
		t.Fatalf("fichier: %q %q", u, where)
	}
}

func TestAPIKeyRoundTrip(t *testing.T) {
	isolate(t)
	keyring.MockInit()
	if k := APIKey(); k != "" {
		t.Fatalf("vide attendu, got %q", k)
	}
	if err := SetAPIKey("perso"); err != nil {
		t.Fatal(err)
	}
	if k := APIKey(); k != "perso" {
		t.Fatalf("got %q", k)
	}
	// Clearing the account keeps the API key.
	SetOpenSubtitles("a", "b")
	if err := ClearOpenSubtitles(); err != nil {
		t.Fatal(err)
	}
	if k := APIKey(); k != "perso" {
		t.Fatalf("clé perdue avec le compte: %q", k)
	}
	if err := ClearAPIKey(); err != nil {
		t.Fatal(err)
	}
	if k := APIKey(); k != "" {
		t.Fatalf("clé non effacée: %q", k)
	}
}

func TestAPIKeyFileFallbackKeepsAccount(t *testing.T) {
	isolate(t)
	keyring.MockInitWithError(errors.New("no dbus"))
	if err := SetOpenSubtitles("bob", "pw"); err != nil {
		t.Fatal(err)
	}
	if err := SetAPIKey("perso"); err != nil {
		t.Fatal(err)
	}
	if u, p, err := OpenSubtitles(); err != nil || u != "bob" || p != "pw" {
		t.Fatalf("compte perdu: %q %q %v", u, p, err)
	}
	if k := APIKey(); k != "perso" {
		t.Fatalf("got %q", k)
	}
	ClearOpenSubtitles()
	if k := APIKey(); k != "perso" {
		t.Fatalf("clé perdue avec le compte: %q", k)
	}
	if err := SetOpenSubtitles("eve", "pw2"); err != nil {
		t.Fatal(err)
	}
	if k := APIKey(); k != "perso" {
		t.Fatalf("clé perdue en changeant de compte: %q", k)
	}
	path := filepath.Join(paths.ConfigDir(), "secrets.json")
	if fi, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("fichier: %v %v", fi, err)
	}
}

func TestHasAPIKeyIsCached(t *testing.T) {
	isolate(t)
	keyring.MockInit()
	gets := 0
	orig := kGet
	t.Cleanup(func() { kGet = orig })
	kGet = func(svc, k string) (string, error) {
		if k == apiKey {
			gets++
		}
		return orig(svc, k)
	}
	forgetHasKey()
	for i := 0; i < 5; i++ {
		if HasAPIKey() {
			t.Fatal("aucune clé attendue")
		}
	}
	if gets != 1 {
		t.Fatalf("trousseau lu %d fois, 1 attendu", gets)
	}
	if err := SetAPIKey("k"); err != nil {
		t.Fatal(err)
	}
	if !HasAPIKey() {
		t.Fatal("cache non invalidé par SetAPIKey")
	}
	if err := ClearAPIKey(); err != nil {
		t.Fatal(err)
	}
	if HasAPIKey() {
		t.Fatal("cache non invalidé par ClearAPIKey")
	}
}

func TestTransmissionLogin(t *testing.T) {
	isolate(t)
	keyring.MockInit()
	if u, p := Transmission(); u != "" || p != "" {
		t.Fatalf("vide attendu: %q %q", u, p)
	}
	if err := SetTransmission("tu", "tp"); err != nil {
		t.Fatal(err)
	}
	if u, p := Transmission(); u != "tu" || p != "tp" {
		t.Fatalf("got %q %q", u, p)
	}

	isolate(t)
	keyring.MockInitWithError(errors.New("no dbus"))
	SetOpenSubtitles("bob", "pw")
	if err := SetTransmission("tu", "tp"); err != nil {
		t.Fatal(err)
	}
	if u, p := Transmission(); u != "tu" || p != "tp" {
		t.Fatalf("fichier: %q %q", u, p)
	}
	if u, _, _ := OpenSubtitles(); u != "bob" {
		t.Fatalf("compte perdu: %q", u)
	}
}

func TestClearAll(t *testing.T) {
	isolate(t)
	keyring.MockInit()
	if Stored() {
		t.Fatal("Stored sans aucun secret")
	}
	if err := SetOpenSubtitles("alice", "s3cret"); err != nil {
		t.Fatal(err)
	}
	if err := SetAPIKey("k"); err != nil {
		t.Fatal(err)
	}
	if err := SetTransmission("tr", "pw"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.ConfigDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(fileData{User: "bob", Pass: "p"}); err != nil {
		t.Fatal(err)
	}
	if !Stored() {
		t.Fatal("Stored faux avec des secrets")
	}
	if err := ClearAll(); err != nil {
		t.Fatal(err)
	}
	if u, _, _ := OpenSubtitles(); u != "" {
		t.Errorf("compte encore là : %q", u)
	}
	if APIKey() != "" || HasAPIKey() {
		t.Error("clé API encore là")
	}
	if u, _ := Transmission(); u != "" {
		t.Errorf("Transmission encore là : %q", u)
	}
	if _, err := os.Stat(filePath()); !os.IsNotExist(err) {
		t.Errorf("fichier de secrets encore là : %v", err)
	}
	if Stored() {
		t.Error("Stored après ClearAll")
	}
}

func TestClearAllWithoutKeyring(t *testing.T) {
	isolate(t)
	keyring.MockInitWithError(errors.New("no secret service"))
	t.Cleanup(keyring.MockInit)
	if err := writeFile(fileData{User: "bob", Pass: "p"}); err != nil {
		t.Fatal(err)
	}
	if err := ClearAll(); err != nil {
		t.Fatalf("ClearAll sans trousseau = %v, attendu nil", err)
	}
	if _, err := os.Stat(filePath()); !os.IsNotExist(err) {
		t.Errorf("fichier de secrets encore là : %v", err)
	}
}
