package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/abroudoux/todown/internal/opensubtitles"
	"strings"

	"github.com/abroudoux/todown/internal/setup"
	"github.com/abroudoux/todown/internal/uninstall"
	"github.com/abroudoux/todown/internal/version"
)

// The settings window (⌘,): the same Setup service as the onboarding, with
// what only the settings change.

// SettingsTool is one tool of the settings.
type SettingsTool struct {
	Name   string     `json:"name"`
	Status ToolStatus `json:"status"`
	Label  string     `json:"label"`
	Detail string     `json:"detail"` // « 7.1 · /opt/homebrew/bin/ffmpeg »
}

// EngineOption is one choice of download engine.
type EngineOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Help  string `json:"help"`
}

// SettingsView is what the settings window shows.
type SettingsView struct {
	FilmsDir      string `json:"films_dir"`
	FilmsDirShown string `json:"films_dir_shown"` // ~ for the home folder
	FilmsDirError string `json:"films_dir_error"`
	FilmsDirHint  string `json:"films_dir_hint"`

	// OpenSubtitles account.
	AccountState     string `json:"account_state"` // configured, skipped or missing
	Account          string `json:"account"`       // « Connecté : marie » or « Aucun compte »
	AccountUser      string `json:"account_user"`
	AccountHint      string `json:"account_hint"`
	Storage          string `json:"storage"` // keyring, file or env
	StorageLabel     string `json:"storage_label"`
	CanEditAccount   bool   `json:"can_edit_account"`
	CanDeleteAccount bool   `json:"can_delete_account"`

	// Personal OpenSubtitles API key (taken over from an older todown).
	APIKeyLabel     string `json:"api_key_label"` // « Clé API personnelle : utilisée », "" without one
	APIKeyHint      string `json:"api_key_hint"`
	CanClearAPIKey  bool   `json:"can_clear_api_key"`
	ClearAPIKeyText string `json:"clear_api_key_text"`
	// AskAPIKey: the account form also asks for the user's own API key
	// (this build has none); HasAPIKey: one is already stored.
	AskAPIKey bool   `json:"ask_api_key"`
	HasAPIKey bool   `json:"has_api_key"`
	APIKeyURL string `json:"api_key_url"`

	Tools         []SettingsTool `json:"tools"`
	ToolsMessage  string         `json:"tools_message"`
	ToolsCommand  string         `json:"tools_command"`
	ToolsAfter    string         `json:"tools_after"`
	CanReinstall  bool           `json:"can_reinstall"`
	ReinstallHelp string         `json:"reinstall_help"`

	Engine  string         `json:"engine"` // chosen
	Engines []EngineOption `json:"engines"`
	// EnginePending: the host still runs the previous engine.
	EnginePending string `json:"engine_pending"`
	EngineNote    string `json:"engine_note"`

	// Texts of the page.
	CheckingText string `json:"checking_text"`
	SavedText    string `json:"saved_text"`
	SaveText     string `json:"save_text"`
	PrepareText  string `json:"prepare_text"`

	Autostart          bool   `json:"autostart"`
	AutostartAvailable bool   `json:"autostart_available"`
	AutostartNote      string `json:"autostart_note"`

	// Version of todown: « Version 0.1.0 », or a development build (rebuilt
	// from its sources, no update check).
	Version        string `json:"version"`
	VersionLabel   string `json:"version_label"`
	CanCheckUpdate bool   `json:"can_check_update"` // « Rechercher une mise à jour »
	UpToDateText   string `json:"up_to_date_text"`  // « todown est à jour (0.1.0) »
}

// Settings reads what the settings window shows.
func (s *Setup) Settings(ctx context.Context) (SettingsView, error) {
	h, err := s.hostFor(ctx)
	if err != nil {
		return SettingsView{}, err
	}
	st, err := h.SetupState(ctx)
	if err != nil {
		return SettingsView{}, err
	}
	v := s.settingsView(st)
	if run, err := h.Status(ctx); err == nil && run.Engine != "" && run.Engine != v.Engine {
		v.EnginePending = EnginePendingNote
	}
	return v, nil
}

func (s *Setup) settingsView(st setup.SetupState) SettingsView {
	ob := view(st)
	v := SettingsView{
		FilmsDir:      st.FilmsDir,
		FilmsDirShown: shortHome(st.FilmsDir, s.home),
		FilmsDirError: st.FilmsDirError,
		FilmsDirHint:  "Emplacement par défaut des films et des listes. Tu peux en choisir un autre à chaque import de liste.",
		AccountState:  st.OpenSubtitles,
		AccountUser:   st.OpenSubtitlesUser,
		AccountHint:   "Gratuit. Il sert à télécharger les sous-titres FR et EN (20 par jour avec un compte, 5 sans).",
		AskAPIKey:     st.AskAPIKey,
		HasAPIKey:     st.HasAPIKey,
		APIKeyURL:     opensubtitles.ConsumersURL,
		Storage:       st.OpenSubtitlesStorage,
		ToolsMessage:  ob.ToolsMessage,
		ToolsCommand:  ob.ToolsCommand,
		ToolsAfter:    ob.ToolsAfter,
		Engine:        st.Engine,
		Engines: []EngineOption{
			{Value: "embedded", Label: "Intégré (recommandé)", Help: "Télécharge dans todown, sans rien installer."},
			{Value: "transmission", Label: "Transmission", Help: "Passe par transmission-daemon, à installer et lancer toi-même (TRANSMISSION_URL, TRANSMISSION_USER, TRANSMISSION_PASS)."},
		},
		EngineNote:   "todown change de moteur dès que plus rien n'est en cours ; les téléchargements en pause restent dans l'ancien moteur.",
		CheckingText: "Vérification…",
		SavedText:    "Compte vérifié et enregistré.",
		SaveText:     "Vérifier et enregistrer",
		PrepareText:  "Préparation…",
	}
	if v.Engine == "" {
		v.Engine = "embedded"
	}
	v.Version = version.Version
	if version.IsRelease(v.Version) {
		v.VersionLabel = "Version " + v.Version
		v.CanCheckUpdate = true
		v.UpToDateText = "todown est à jour (" + v.Version + ")"
	} else {
		v.VersionLabel = "Version de développement (se recompile depuis les sources)"
	}

	configured := st.OpenSubtitles == setup.OpenSubtitlesConfigured
	if configured && st.OpenSubtitlesUser != "" {
		v.Account = "Connecté : " + st.OpenSubtitlesUser
	} else {
		v.Account = "Aucun compte"
	}
	switch st.OpenSubtitlesStorage {
	case "file":
		v.StorageLabel = "Enregistré dans un fichier lisible par toi seul (aucun trousseau disponible sur ce système)."
	default:
		v.StorageLabel = "Enregistré dans le trousseau du système."
	}
	if st.PersonalAPIKey {
		v.APIKeyLabel = "Clé API personnelle : utilisée"
		v.APIKeyHint = "Reprise de l'ancienne installation de todown. Efface-la pour utiliser la clé de l'app."
		if st.AskAPIKey {
			v.APIKeyHint = "Ta clé API OpenSubtitles. Sans elle, pas de sous-titres. Pour la changer, saisis-en une nouvelle ci-dessous."
		}
		v.CanClearAPIKey = true
		v.ClearAPIKeyText = "Effacer"
	}
	v.CanEditAccount = true // always set in the app (no environment variables)
	v.CanDeleteAccount = configured && v.CanEditAccount

	for i, t := range st.Tools {
		row := ob.Tools[i]
		var detail []string
		if t.Version != "" {
			detail = append(detail, t.Version)
		}
		if t.Path != "" {
			detail = append(detail, t.Path)
		}
		v.Tools = append(v.Tools, SettingsTool{Name: t.Name, Status: row.Status, Label: row.Label, Detail: strings.Join(detail, " · ")})
		v.CanReinstall = v.CanReinstall || t.Installable
	}
	if !v.CanReinstall {
		v.ReinstallHelp = "Aucun outil n'est encore téléchargeable pour cette plateforme : todown utilise ceux de ton système."
	}

	switch {
	case s.autostart == nil:
		v.AutostartNote = "Non disponible sur ce système."
	default:
		on, err := s.autostart.IsEnabled()
		if err != nil {
			v.AutostartNote = "Non disponible sur ce système."
		} else {
			v.Autostart, v.AutostartAvailable = on, true
			v.AutostartNote = "todown s'ouvre, avec sa fenêtre, à l'ouverture de ta session, pour reprendre les téléchargements."
		}
	}
	return v
}

// ClearOpenSubtitles is « Supprimer le compte ».
func (s *Setup) ClearOpenSubtitles(ctx context.Context) error {
	h, err := s.hostFor(ctx)
	if err != nil {
		return err
	}
	return h.ClearOpenSubtitles(ctx)
}

// ClearAPIKey is « Effacer » of the personal API key.
func (s *Setup) ClearAPIKey(ctx context.Context) error {
	h, err := s.hostFor(ctx)
	if err != nil {
		return err
	}
	return h.ClearAPIKey(ctx)
}

// Migration says what the migration of an older todown is doing (loading
// screen) and what it could not take over.
func (s *Setup) Migration() MigrationView { return s.migration.view() }

// SetEngine chooses the download engine, used from the host's next start.
func (s *Setup) SetEngine(ctx context.Context, engine string) error {
	h, err := s.hostFor(ctx)
	if err != nil {
		return err
	}
	return h.SetEngine(ctx, engine)
}

// ReinstallTools downloads again the tools todown can download; progress
// goes out as setup:progress events.
func (s *Setup) ReinstallTools(ctx context.Context) error {
	h, err := s.hostFor(ctx)
	if err != nil {
		return err
	}
	return installError(h.ReinstallTools(ctx, s.progress))
}

// SetAutostart is « Lancer au démarrage de la session ».
func (s *Setup) SetAutostart(on bool) error {
	if s.autostart == nil {
		return errors.New("lancement au démarrage de la session non disponible sur ce système")
	}
	var err error
	if on {
		err = s.autostart.Enable()
	} else {
		err = s.autostart.Disable()
	}
	if err != nil {
		return fmt.Errorf("lancement au démarrage de la session : %w", err)
	}
	return nil
}

// UninstallPlan lists what « Désinstaller todown… » removes, for the
// confirmation.
func (s *Setup) UninstallPlan() []string {
	var labels []string
	for _, it := range s.uninstallPlan(s.exe) {
		labels = append(labels, it.Label)
	}
	return labels
}

// Uninstall is « Désinstaller » of the confirmation: it stops the downloads
// and the host (a film being converted stops it, and nothing is removed),
// turns off the opening with the session, removes everything but the films
// and quits. When something could not be removed, the app stays open and
// the errors are returned, one per line.
func (s *Setup) Uninstall(ctx context.Context) error {
	h, err := s.hostFor(ctx)
	if err != nil {
		return err
	}
	// From here nothing may start the host again (the main window, the
	// keep-alive): it would come back while its folders are removed.
	s.hold(true)
	s.mu.Lock()
	s.host = nil
	s.mu.Unlock()
	if err := uninstall.StopDownloads(ctx, h); err != nil {
		s.hold(false)
		return err
	}
	var errs []error
	if s.autostart != nil {
		if on, err := s.autostart.IsEnabled(); err == nil && on {
			if err := s.autostart.Disable(); err != nil {
				errs = append(errs, fmt.Errorf("lancement au démarrage de la session : %w", err))
			}
		}
	}
	errs = append(errs, s.uninstallRun(s.exe)...)
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	if s.quit != nil {
		s.quit()
	}
	return nil
}

func (s *Setup) hold(held bool) {
	if s.holdHost != nil {
		s.holdHost(held)
	}
}
