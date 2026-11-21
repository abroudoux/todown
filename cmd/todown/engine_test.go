package main

import (
	"path/filepath"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/secrets"
	"github.com/abroudoux/todown/internal/transmission"
)

func TestTransmissionSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("TODOWN_STATE_DIR", filepath.Join(home, "state"))
	for _, k := range []string{"TRANSMISSION_URL", "TRANSMISSION_USER", "TRANSMISSION_PASS"} {
		t.Setenv(k, "")
	}
	keyring.MockInit()

	if u, user, pass := transmissionSettings(); u != transmission.DefaultURL || user != "" || pass != "" {
		t.Fatalf("défaut: %q %q %q", u, user, pass)
	}
	if err := config.Save(config.Config{TransmissionURL: "http://nas:9091/transmission/rpc"}); err != nil {
		t.Fatal(err)
	}
	if err := secrets.SetTransmission("tu", "tp"); err != nil {
		t.Fatal(err)
	}
	if u, user, pass := transmissionSettings(); u != "http://nas:9091/transmission/rpc" || user != "tu" || pass != "tp" {
		t.Fatalf("repris: %q %q %q", u, user, pass)
	}
	t.Setenv("TRANSMISSION_URL", "http://env/rpc")
	t.Setenv("TRANSMISSION_USER", "eu")
	t.Setenv("TRANSMISSION_PASS", "ep")
	if u, user, pass := transmissionSettings(); u != "http://env/rpc" || user != "eu" || pass != "ep" {
		t.Fatalf("environnement: %q %q %q", u, user, pass)
	}
}
