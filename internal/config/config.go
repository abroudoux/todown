// Package config holds the user settings of todown (config.json in the config
// folder), shared by the CLI, the background processes and the app.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/abroudoux/todown/internal/paths"
)

// Download engines.
const (
	EngineEmbedded     = "embedded"
	EngineTransmission = "transmission"
)

type Config struct {
	FilmsDir  string `json:"films_dir,omitempty"`  // default folder of the films; empty = ~/films
	SetupDone bool   `json:"setup_done,omitempty"` // the first-launch onboarding was completed
	Engine    string `json:"engine,omitempty"`     // EngineEmbedded (default when empty) or EngineTransmission

	// TransmissionURL: RPC address of transmission-daemon, taken over from
	// an older todown (TRANSMISSION_URL wins); empty = the local default.
	TransmissionURL string `json:"transmission_url,omitempty"`

	// OpenSubtitlesSkipped: the user chose « Passer » for the account.
	OpenSubtitlesSkipped bool `json:"opensubtitles_skipped,omitempty"`

	// UpdateSkipped: the release the user chose to ignore (« Ignorer cette
	// version »); automatic checks stop offering it.
	UpdateSkipped string `json:"update_skipped,omitempty"`
}

// EngineName is the download engine, "embedded" when unset.
func (c Config) EngineName() string {
	if c.Engine == "" {
		return EngineEmbedded
	}
	return c.Engine
}

func path() string { return filepath.Join(paths.ConfigDir(), "config.json") }

// legacyPath is where older versions kept config.json (the state folder).
func legacyPath() string { return filepath.Join(paths.StateDir(), "config.json") }

// Load returns the settings; a missing or unreadable file gives the defaults.
// A config.json left in the state folder by older versions is read when the
// new one does not exist yet (Save then writes the new location).
func Load() Config {
	var c Config
	data, err := os.ReadFile(path())
	if errors.Is(err, os.ErrNotExist) {
		data, err = os.ReadFile(legacyPath())
	}
	if err == nil {
		_ = json.Unmarshal(data, &c)
	}
	return c
}

func Save(c Config) error {
	if err := os.MkdirAll(paths.ConfigDir(), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path())
}

// FilmsDir is the default folder of the films.
func FilmsDir() string {
	if d := Load().FilmsDir; d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "films")
}

// FilmsDirAvailable reports whether the films folder exists (it is not created).
func FilmsDirAvailable() bool {
	fi, err := os.Stat(FilmsDir())
	return err == nil && fi.IsDir()
}

// ValidateFilmsDir resolves dir (see ResolveDir), creates it and proves it is
// writable with a probe file. It returns the resolved path.
func ValidateFilmsDir(dir string) (string, error) {
	dir, err := ResolveDir(dir)
	if err != nil {
		return "", err
	}
	probe := filepath.Join(dir, ".todown-write-test")
	if err := os.WriteFile(probe, nil, 0o600); err != nil {
		return "", fmt.Errorf("dossier pas inscriptible : %s", dir)
	}
	_ = os.Remove(probe)
	return dir, nil
}

// SetFilmsDir changes the default folder of the films. It must be a writable
// folder (created if needed); "~" is expanded.
func SetFilmsDir(dir string) error {
	dir, err := ValidateFilmsDir(dir)
	if err != nil {
		return err
	}
	c := Load()
	c.FilmsDir = dir
	return Save(c)
}

// ResolveDir expands "~", makes dir absolute and creates it if needed.
func ResolveDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", errors.New("dossier vide")
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, strings.TrimPrefix(dir, "~"))
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("dossier inutilisable: %w", err)
	}
	return dir, nil
}
