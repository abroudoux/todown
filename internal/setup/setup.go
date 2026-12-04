// Package setup is the first-launch onboarding of the app: tools, films
// folder, then the OpenSubtitles account (optional). Everything stays
// changeable later in the settings.
package setup

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/opensubtitles"
	"github.com/abroudoux/todown/internal/paths"
	"github.com/abroudoux/todown/internal/secrets"
	"github.com/abroudoux/todown/internal/tools"
)

// OpenSubtitles account states.
const (
	OpenSubtitlesConfigured = "configured"
	OpenSubtitlesSkipped    = "skipped"
	OpenSubtitlesMissing    = "missing"
)

// SetupState is what the onboarding shows.
type SetupState struct {
	Tools      []tools.Check `json:"tools"`
	FilmsDir   string        `json:"films_dir"`
	FilmsDirOK bool          `json:"films_dir_ok"`
	// FilmsDirError: the chosen films folder is missing (unplugged disk…).
	// Empty when no folder was chosen yet.
	FilmsDirError string `json:"films_dir_error,omitempty"`
	// DefaultFilmsDir is the folder proposed by the onboarding: todown in
	// the videos folder of the OS.
	DefaultFilmsDir string `json:"default_films_dir"`
	OpenSubtitles   string `json:"opensubtitles"` // "configured", "skipped" or "missing"
	// OpenSubtitlesUser is the stored username (never the password).
	OpenSubtitlesUser string `json:"opensubtitles_user,omitempty"`
	// OpenSubtitlesStorage is where the account is (or would be) kept:
	// "keyring", or "file" (no usable keyring).
	OpenSubtitlesStorage string `json:"opensubtitles_storage"`
	// PersonalAPIKey: a personal OpenSubtitles API key is stored (taken over
	// from an older todown); it is used instead of the app's own key.
	PersonalAPIKey bool `json:"personal_api_key,omitempty"`
	// AskAPIKey: this build has no API key of its own, so the user enters
	// theirs (created on ConsumersURL); without one, no subtitles.
	AskAPIKey bool `json:"ask_api_key,omitempty"`
	// HasAPIKey: an API key is available (environment, stored or the app's).
	HasAPIKey bool `json:"has_api_key"`
	// Engine is the configured download engine: "embedded" or "transmission".
	Engine string `json:"engine"`
	Done   bool   `json:"done"`
}

// Seams for tests.
var (
	checkAll = tools.CheckAll
	manifest = tools.Manifest
	install  = tools.Install
)

// State reads the current state of the onboarding.
func State() SetupState {
	c := config.Load()
	s := SetupState{
		Tools:           checkTools(),
		FilmsDir:        config.FilmsDir(),
		FilmsDirOK:      config.FilmsDirAvailable(),
		DefaultFilmsDir: DefaultFilmsDir(),
		Engine:          c.EngineName(),
		Done:            c.SetupDone,
		PersonalAPIKey:  secrets.HasAPIKey(),
		AskAPIKey:       !opensubtitles.HasAppKey(),
		HasAPIKey:       opensubtitles.HasAPIKey(),
	}
	s.OpenSubtitlesUser, s.OpenSubtitlesStorage = secrets.Account()
	s.OpenSubtitles = openSubtitlesState(c, s.OpenSubtitlesUser)
	if c.FilmsDir != "" && !s.FilmsDirOK {
		s.FilmsDirError = "dossier des films introuvable : " + c.FilmsDir + " (disque débranché ?)"
	}
	return s
}

// DefaultFilmsDir is todown in the videos folder of the OS.
func DefaultFilmsDir() string { return filepath.Join(paths.VideosDir(), "todown") }

// checkTools is checkAll with Installable: the tool's archive is published
// for this platform (its checksum is known).
func checkTools() []tools.Check {
	published := map[string]bool{}
	for _, t := range manifest(runtime.GOOS, runtime.GOARCH) {
		published[t.Name] = t.SHA256 != ""
	}
	out := checkAll()
	for i := range out {
		out[i].Installable = published[out[i].Name]
	}
	return out
}

// openSubtitlesState: user is the stored (or environment) username.
func openSubtitlesState(c config.Config, user string) string {
	if user != "" {
		return OpenSubtitlesConfigured
	}
	if c.OpenSubtitlesSkipped {
		return OpenSubtitlesSkipped
	}
	return OpenSubtitlesMissing
}

// InstallMissing downloads the tools that are not installed, one after the
// other; progress (may be nil) receives each tool's bytes.
func InstallMissing(ctx context.Context, progress func(tool string, done, total int64)) error {
	installed := map[string]bool{}
	for _, c := range checkAll() {
		installed[c.Name] = c.Installed
	}
	var missing []tools.Tool
	for _, t := range manifest(runtime.GOOS, runtime.GOARCH) {
		if !installed[t.Name] {
			missing = append(missing, t)
		}
	}
	if len(missing) == 0 {
		for name, ok := range installed {
			if !ok {
				return fmt.Errorf("%s : pas de version téléchargeable pour cette plateforme, installe-le avec ton gestionnaire de paquets", name)
			}
		}
		return nil
	}
	defer tools.CleanArchives()
	for _, t := range missing {
		err := install(ctx, t, func(done, total int64) {
			if progress != nil {
				progress(t.Name, done, total)
			}
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// ReinstallTools downloads again every tool published for this platform,
// installed or not (settings « Réinstaller »).
func ReinstallTools(ctx context.Context, progress func(tool string, done, total int64)) error {
	var published []tools.Tool
	for _, t := range manifest(runtime.GOOS, runtime.GOARCH) {
		if t.SHA256 != "" {
			published = append(published, t)
		}
	}
	if len(published) == 0 {
		return errors.New("aucun outil n'est encore téléchargeable pour cette plateforme")
	}
	defer tools.CleanArchives()
	for _, t := range published {
		err := install(ctx, t, func(done, total int64) {
			if progress != nil {
				progress(t.Name, done, total)
			}
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// SetEngine chooses the download engine: "embedded" or "transmission". The
// host uses it from its next start.
func SetEngine(name string) error {
	if name != config.EngineEmbedded && name != config.EngineTransmission {
		return fmt.Errorf("moteur inconnu : %s", name)
	}
	c := config.Load()
	c.Engine = name
	return config.Save(c)
}

// SetFilmsDir chooses the films folder: it must be writable (created if
// needed).
func SetFilmsDir(dir string) error { return config.SetFilmsDir(dir) }

// SetOpenSubtitles checks the account with OpenSubtitles (/login) and only
// then stores it in the keyring (or the fallback file). key is the user's
// own API key: "" keeps the one already available (stored or the app's).
// pass "" keeps the stored password when user is the stored account (the
// settings show it masked, never filled in).
func SetOpenSubtitles(key, user, pass string) error {
	key, user, pass = strings.TrimSpace(key), strings.TrimSpace(user), strings.TrimSpace(pass)
	if pass == "" && user != "" {
		if u, p, err := secrets.OpenSubtitles(); err == nil && u == user {
			pass = p
		}
	}
	if key == "" && !opensubtitles.HasAPIKey() {
		return errors.New("clé API requise : crée-la sur " + opensubtitles.ConsumersURL)
	}
	if user == "" || pass == "" {
		return errors.New("identifiant et mot de passe requis")
	}
	httpClient := &http.Client{Timeout: 30 * time.Second}
	var err error
	if key != "" {
		err = opensubtitles.CheckLoginWithKey(httpClient, key, user, pass)
	} else {
		err = opensubtitles.CheckLogin(httpClient, user, pass)
	}
	if err != nil {
		return err
	}
	if key != "" {
		if err := secrets.SetAPIKey(key); err != nil {
			return err
		}
	}
	if err := secrets.SetOpenSubtitles(user, pass); err != nil {
		return err
	}
	return setSkipped(false)
}

// SkipOpenSubtitles records « Passer »: subtitles can be set up later.
func SkipOpenSubtitles() error { return setSkipped(true) }

// ClearOpenSubtitles removes the stored account (settings « Supprimer le
// compte »).
func ClearOpenSubtitles() error {
	err := secrets.ClearOpenSubtitles()
	if err != nil && secrets.Backend() == "file" {
		// No usable keyring: the account was in the file, now removed; the
		// error is the keyring's own and nothing is left there.
		if u, _, rerr := secrets.OpenSubtitles(); rerr == nil && u == "" {
			err = nil
		}
	}
	return err
}

// ClearAPIKey forgets the personal OpenSubtitles API key (settings
// « Effacer »): the app's own key is used again.
func ClearAPIKey() error { return secrets.ClearAPIKey() }

func setSkipped(on bool) error {
	c := config.Load()
	if c.OpenSubtitlesSkipped == on {
		return nil
	}
	c.OpenSubtitlesSkipped = on
	return config.Save(c)
}

// Finish ends the onboarding. The tools must be installed and the films
// folder usable; the OpenSubtitles account is optional.
func Finish() error {
	for _, t := range checkAll() {
		if !t.Installed {
			return fmt.Errorf("%s n'est pas installé", t.Name)
		}
	}
	if !config.FilmsDirAvailable() {
		return fmt.Errorf("dossier des films introuvable : %s", config.FilmsDir())
	}
	if _, err := config.ValidateFilmsDir(config.FilmsDir()); err != nil {
		return fmt.Errorf("dossier des films inutilisable : %w", err)
	}
	c := config.Load()
	c.SetupDone = true
	return config.Save(c)
}
