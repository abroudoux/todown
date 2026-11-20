// Package config holds the user settings of todown (config.json in the state
// folder), shared by the CLI, the background processes and the app.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/abroudoux/todown/internal/jobs"
)

type Config struct {
	FilmsDir string `json:"films_dir,omitempty"` // default folder of the films; empty = ~/films
}

func path() string { return filepath.Join(jobs.Dir(), "config.json") }

// Load returns the settings; a missing or unreadable file gives the defaults.
func Load() Config {
	var c Config
	data, err := os.ReadFile(path())
	if err == nil {
		_ = json.Unmarshal(data, &c)
	}
	return c
}

func Save(c Config) error {
	if err := os.MkdirAll(jobs.Dir(), 0o755); err != nil {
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

// SetFilmsDir changes the default folder of the films. It must be an
// existing folder (or be creatable); "~" is expanded.
func SetFilmsDir(dir string) error {
	dir, err := ResolveDir(dir)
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
