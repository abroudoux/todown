package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/abroudoux/todown/internal/setup"
	"github.com/abroudoux/todown/internal/tools"
	"github.com/abroudoux/todown/internal/version"
)

type fakeAutostart struct {
	on  bool
	err error
}

func (a *fakeAutostart) IsEnabled() (bool, error) { return a.on, a.err }
func (a *fakeAutostart) Enable() error {
	if a.err != nil {
		return a.err
	}
	a.on = true
	return nil
}
func (a *fakeAutostart) Disable() error { a.on = false; return a.err }

// configured: everything set up, account in the keyring.
func configured() *fakeHost {
	return &fakeHost{state: setup.SetupState{
		Tools: []tools.Check{
			{Name: "ffmpeg", Installed: true, Path: "/opt/homebrew/bin/ffmpeg", Version: "7.1"},
			{Name: "ffprobe", Installed: true, Path: "/opt/homebrew/bin/ffprobe", Version: "7.1"},
		},
		FilmsDir: "/home/films", FilmsDirOK: true, DefaultFilmsDir: "/home/Movies/todown",
		OpenSubtitles: setup.OpenSubtitlesConfigured, OpenSubtitlesUser: "marie", OpenSubtitlesStorage: "keyring",
		Engine: "embedded", Done: true,
	}}
}

func newSettings(h *fakeHost) (*Setup, *fakeAutostart) {
	s, _ := newSetup(h)
	a := &fakeAutostart{}
	s.autostart = a
	s.home = "/home"
	return s, a
}

func TestSettingsShowsState(t *testing.T) {
	s, _ := newSettings(configured())
	v, err := s.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if v.FilmsDir != "/home/films" || v.FilmsDirShown != "~/films" || v.FilmsDirError != "" {
		t.Fatalf("dossier: %+v", v)
	}
	if v.Account != "Compte : marie" || v.Storage != "keyring" || !strings.Contains(v.StorageLabel, "trousseau") || !v.CanDeleteAccount || !v.CanEditAccount {
		t.Fatalf("compte: %q %q %q %v", v.Account, v.Storage, v.StorageLabel, v.CanDeleteAccount)
	}
	if len(v.Tools) != 2 || v.Tools[0].Label != "installé ✓" || v.Tools[0].Detail != "7.1 · /opt/homebrew/bin/ffmpeg" {
		t.Fatalf("outils: %+v", v.Tools)
	}
	// Nothing published for this platform: no reinstall, and why.
	if v.CanReinstall || v.ReinstallHelp == "" {
		t.Fatalf("réinstallation: %v %q", v.CanReinstall, v.ReinstallHelp)
	}
	if v.Engine != "embedded" || len(v.Engines) != 2 || v.Engines[0].Label != "Intégré (recommandé)" || v.EngineNote == "" {
		t.Fatalf("moteur: %+v", v)
	}
	if v.Autostart || !v.AutostartAvailable {
		t.Fatalf("démarrage: %v %v", v.Autostart, v.AutostartAvailable)
	}
}

func TestSettingsAccountStorage(t *testing.T) {
	h := configured()
	s, _ := newSettings(h)
	h.state.OpenSubtitlesStorage = "file"
	v, _ := s.Settings(context.Background())
	if v.Storage != "file" || !strings.Contains(v.StorageLabel, "fichier") {
		t.Fatalf("fichier: %q", v.StorageLabel)
	}
	h.state.OpenSubtitles, h.state.OpenSubtitlesUser, h.state.OpenSubtitlesStorage = setup.OpenSubtitlesSkipped, "", "keyring"
	v, _ = s.Settings(context.Background())
	if v.Account != "Aucun compte" || v.CanDeleteAccount || !v.CanEditAccount {
		t.Fatalf("sans compte: %+v", v)
	}
}

func TestSettingsDeleteAccount(t *testing.T) {
	h := configured()
	s, _ := newSettings(h)
	if err := s.ClearOpenSubtitles(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Settings(context.Background()); v.Account != "Aucun compte" {
		t.Fatalf("après suppression: %q", v.Account)
	}
}

func TestSettingsEngine(t *testing.T) {
	h := configured()
	s, _ := newSettings(h)
	if err := s.SetEngine(context.Background(), "transmission"); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Settings(context.Background()); v.Engine != "transmission" {
		t.Fatalf("moteur: %q", v.Engine)
	}
	if err := s.SetEngine(context.Background(), "autre"); err == nil {
		t.Fatal("moteur inconnu accepté")
	}
}

func TestSettingsReinstall(t *testing.T) {
	h := configured()
	h.state.Tools[0].Installable = true
	s, a := newSettings(h)
	_ = a
	v, _ := s.Settings(context.Background())
	if !v.CanReinstall {
		t.Fatal("réinstallation impossible alors que ffmpeg est publié")
	}
	var events []Progress
	s.emit = func(name string, data any) { events = append(events, data.(Progress)) }
	if err := s.ReinstallTools(context.Background()); err != nil || !h.reinstalled || len(events) != 1 || events[0].Percent != 100 {
		t.Fatalf("réinstallation: %v %v %+v", err, h.reinstalled, events)
	}
	h.installErr = errors.New("ffmpeg : " + tools.OfflineMsg + " (dial)")
	if err := s.ReinstallTools(context.Background()); err == nil || err.Error() != "Pas de connexion internet" {
		t.Fatalf("hors ligne: %v", err)
	}
}

func TestSettingsAutostart(t *testing.T) {
	s, a := newSettings(configured())
	if err := s.SetAutostart(true); err != nil || !a.on {
		t.Fatalf("activer: %v %v", err, a.on)
	}
	if v, _ := s.Settings(context.Background()); !v.Autostart {
		t.Fatal("activé mais affiché désactivé")
	}
	if err := s.SetAutostart(false); err != nil || a.on {
		t.Fatalf("désactiver: %v %v", err, a.on)
	}
	a.err = errors.New("autostart is not supported on this platform")
	v, _ := s.Settings(context.Background())
	if v.AutostartAvailable || v.AutostartNote == "" {
		t.Fatalf("indisponible: %+v", v)
	}
	if err := s.SetAutostart(true); err == nil || !strings.Contains(err.Error(), "démarrage") {
		t.Fatalf("erreur: %v", err)
	}
	s.autostart = nil
	if v, _ := s.Settings(context.Background()); v.AutostartAvailable {
		t.Fatal("sans gestionnaire: disponible")
	}
}

// The chosen engine shows at once; while the host still runs the old one,
// the settings say when the new one takes over.
func TestSettingsEnginePending(t *testing.T) {
	h := configured()
	s, _ := newSettings(h)
	if v, _ := s.Settings(context.Background()); v.EnginePending != "" {
		t.Fatalf("rien en attente: %q", v.EnginePending)
	}
	s.SetEngine(context.Background(), "transmission")
	h.running = "embedded"
	v, _ := s.Settings(context.Background())
	if v.Engine != "transmission" || v.EnginePending != "Le nouveau moteur prendra le relais dès que les téléchargements en cours seront terminés." {
		t.Fatalf("en attente: %q %q", v.Engine, v.EnginePending)
	}
	if !strings.Contains(v.AutostartNote, "fenêtre") {
		t.Fatalf("note démarrage: %q", v.AutostartNote)
	}
}

func TestSettingsPersonalAPIKey(t *testing.T) {
	h := configured()
	s, _ := newSettings(h)
	if v, _ := s.Settings(context.Background()); v.APIKeyLabel != "" || v.CanClearAPIKey {
		t.Fatalf("sans clé: %+v", v)
	}
	h.state.PersonalAPIKey = true
	v, _ := s.Settings(context.Background())
	if v.APIKeyLabel != "Clé API personnelle : utilisée" || !v.CanClearAPIKey || v.ClearAPIKeyText != "Effacer" {
		t.Fatalf("avec clé: %+v", v)
	}
	if err := s.ClearAPIKey(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Settings(context.Background()); v.CanClearAPIKey {
		t.Fatalf("après effacement: %+v", v)
	}
}

func TestSettingsVersion(t *testing.T) {
	old := version.Version
	t.Cleanup(func() { version.Version = old })
	s, _ := newSettings(configured())

	version.Version = "0.1.0"
	v, _ := s.Settings(context.Background())
	if v.Version != "0.1.0" || v.VersionLabel != "Version 0.1.0" || !v.CanCheckUpdate || v.UpToDateText != "todown est à jour (0.1.0)" {
		t.Fatalf("publiée : %+v", v)
	}

	version.Version = "0.1.0-dev.20261203"
	v, _ = s.Settings(context.Background())
	if v.VersionLabel != "Version de développement (se recompile depuis les sources)" || v.CanCheckUpdate {
		t.Fatalf("développement : %q %v", v.VersionLabel, v.CanCheckUpdate)
	}
}
