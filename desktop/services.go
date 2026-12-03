package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/abroudoux/todown/internal/core"
	"github.com/abroudoux/todown/internal/opensubtitles"
	"github.com/abroudoux/todown/internal/setup"
	"github.com/abroudoux/todown/internal/tools"
	"github.com/abroudoux/todown/internal/uninstall"
)

// ProgressEvent carries the progress of InstallMissing (a Progress).
const ProgressEvent = "setup:progress"

// PingEvery: the app tells the host it is open that often, so the host does
// not stop while the window is open.
const PingEvery = 30 * time.Second

// setupHost is the part of the host's API the onboarding uses
// (*client.Client).
type setupHost interface {
	SetupState(ctx context.Context) (setup.SetupState, error)
	InstallMissing(ctx context.Context, progress func(tool string, done, total int64)) error
	SetupFilmsDir(ctx context.Context, dir string) (string, error)
	SetOpenSubtitles(ctx context.Context, key, user, pass string) error
	SkipOpenSubtitles(ctx context.Context) error
	FinishSetup(ctx context.Context) error
	ClearOpenSubtitles(ctx context.Context) error
	ClearAPIKey(ctx context.Context) error
	SetEngine(ctx context.Context, engine string) error
	ReinstallTools(ctx context.Context, progress func(tool string, done, total int64)) error
	// Status tells the engine the host runs (settings).
	Status(ctx context.Context) (core.APIStatus, error)
	Ping(ctx context.Context) error
	// Delete and Shutdown stop the downloads before an uninstall.
	Delete(ctx context.Context, hashes ...string) (core.DeleteResult, error)
	Shutdown(ctx context.Context) error
}

// Setup is the Wails service of the first-launch onboarding. It is a
// client of the todown host: every change goes through it.
type Setup struct {
	connect func(ctx context.Context) (setupHost, error)
	emit    func(name string, data any)
	// pickDir shows the native folder picker; "" means cancelled.
	pickDir func(title, start string) (string, error)
	// autostart registers the app to open with the session (nil: not
	// available).
	autostart autostarter
	home      string
	// migration of an older todown, shown while loading.
	migration *migration

	// Uninstall: exe is this app's executable; uninstallPlan and
	// uninstallRun are uninstall.Plan and uninstall.Run (replaced by the
	// tests); holdHost stops (true) or allows again the connections to the
	// host, so that nothing starts it again while uninstalling; quit closes
	// the app once everything is removed.
	exe           string
	uninstallPlan func(exe string) []uninstall.Item
	uninstallRun  func(exe string) []error
	holdHost      func(held bool)
	quit          func()

	mu   sync.Mutex
	host setupHost
}

// autostarter is the « Lancer au démarrage de la session » switch
// (*application.AutostartManager).
type autostarter interface {
	IsEnabled() (bool, error)
	Enable() error
	Disable() error
}

// NewSetup reaches the host through connect (shared with Todown).
func NewSetup(connect func(ctx context.Context) (setupHost, error), emit func(name string, data any), pickDir func(title, start string) (string, error), autostart autostarter) *Setup {
	home, _ := os.UserHomeDir()
	exe, _ := os.Executable()
	return &Setup{
		connect: connect, emit: emit, pickDir: pickDir, autostart: autostart, home: home,
		exe: exe, uninstallPlan: uninstall.Plan, uninstallRun: uninstall.Run,
	}
}

// ToolStatus is the state of a tool on the tools screen.
type ToolStatus string

const (
	ToolInstalled   ToolStatus = "installed"
	ToolMissing     ToolStatus = "missing"     // todown can download it
	ToolUnavailable ToolStatus = "unavailable" // missing, no download yet
)

// ToolRow is one line of the tools screen.
type ToolRow struct {
	Name      string     `json:"name"`
	Installed bool       `json:"installed"`
	Status    ToolStatus `json:"status"`
	Label     string     `json:"label"` // « installé ✓ », « à installer » or « non disponible »
}

// OnboardingState is what the onboarding screens show.
type OnboardingState struct {
	Done  bool      `json:"done"`
	Tools []ToolRow `json:"tools"`
	// ToolsReady: every tool is installed (« Continuer » is possible).
	ToolsReady bool `json:"tools_ready"`
	// CanInstall: a missing tool can be downloaded (« Installer »).
	CanInstall bool `json:"can_install"`
	// ToolsMessage explains the missing tools todown cannot download yet and
	// how to install them: paste ToolsCommand in a terminal (« Copier »),
	// then ToolsAfter.
	ToolsMessage string `json:"tools_message"`
	ToolsCommand string `json:"tools_command"`
	ToolsAfter   string `json:"tools_after"`
	// FilmsDir is the films folder: the current one when it exists, else
	// the proposal (todown in the videos folder of the OS).
	FilmsDir   string `json:"films_dir"`
	FilmsDirOK bool   `json:"films_dir_ok"`
	// FilmsDirError: the chosen folder is missing (unplugged disk…); it is
	// shown as is, with this message, instead of the default.
	FilmsDirError string `json:"films_dir_error"`
	OpenSubtitles string `json:"opensubtitles"` // "configured", "skipped" or "missing"
	// AskAPIKey: the user enters their own OpenSubtitles API key (this
	// build has none); HasAPIKey: one is already stored.
	AskAPIKey bool `json:"ask_api_key"`
	HasAPIKey bool `json:"has_api_key"`
	// APIKeyURL is where the API key is created.
	APIKeyURL string `json:"api_key_url"`
	// CanFinish: the tools are installed and the films folder usable.
	CanFinish bool `json:"can_finish"`
}

// Progress is one setup:progress event.
type Progress struct {
	Tool    string `json:"tool"`
	Done    int64  `json:"done"`
	Total   int64  `json:"total"`
	Percent int    `json:"percent"` // 0-100, 0 when the size is unknown
}

func (s *Setup) hostFor(ctx context.Context) (setupHost, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.host == nil {
		h, err := s.connect(ctx)
		if err != nil {
			return nil, err
		}
		s.host = h
	}
	return s.host, nil
}

// State reads the onboarding state from the host.
func (s *Setup) State(ctx context.Context) (OnboardingState, error) {
	h, err := s.hostFor(ctx)
	if err != nil {
		return OnboardingState{}, err
	}
	st, err := h.SetupState(ctx)
	if err != nil {
		return OnboardingState{}, err
	}
	return view(st), nil
}

func view(st setup.SetupState) OnboardingState {
	v := OnboardingState{
		Done:          st.Done,
		ToolsReady:    true,
		FilmsDir:      st.FilmsDir,
		FilmsDirOK:    st.FilmsDirOK,
		FilmsDirError: st.FilmsDirError,
		OpenSubtitles: st.OpenSubtitles,
		AskAPIKey:     st.AskAPIKey,
		HasAPIKey:     st.HasAPIKey,
		APIKeyURL:     opensubtitles.ConsumersURL,
	}
	if !st.FilmsDirOK && st.FilmsDirError == "" && st.DefaultFilmsDir != "" {
		v.FilmsDir = st.DefaultFilmsDir
	}
	var unavailable []string
	for _, t := range st.Tools {
		row := ToolRow{Name: t.Name, Installed: t.Installed, Status: ToolInstalled, Label: "installé ✓"}
		switch {
		case t.Installed:
		case t.Installable:
			row.Status, row.Label = ToolMissing, "à installer"
			v.CanInstall = true
		default:
			row.Status, row.Label = ToolUnavailable, "non disponible"
			unavailable = append(unavailable, t.Name)
		}
		v.ToolsReady = v.ToolsReady && t.Installed
		v.Tools = append(v.Tools, row)
	}
	m := tools.ManualInstall(runtime.GOOS)
	switch len(unavailable) {
	case 0:
	case 1:
		v.ToolsMessage = unavailable[0] + " ne peut pas encore être installé automatiquement. " + m.Steps
	default:
		v.ToolsMessage = strings.Join(unavailable, " et ") + " ne peuvent pas encore être installés automatiquement (ffprobe est fourni avec ffmpeg). " + m.Steps
	}
	if len(unavailable) > 0 {
		v.ToolsCommand, v.ToolsAfter = m.Command, m.After
	}
	v.CanFinish = v.ToolsReady && st.FilmsDirOK
	return v
}

// InstallMissing downloads the missing tools in the host; progress goes
// out as setup:progress events.
func (s *Setup) InstallMissing(ctx context.Context) error {
	h, err := s.hostFor(ctx)
	if err != nil {
		return err
	}
	return installError(h.InstallMissing(ctx, s.progress))
}

// progress sends one setup:progress event.
func (s *Setup) progress(tool string, done, total int64) {
	p := Progress{Tool: tool, Done: done, Total: total}
	if total > 0 {
		p.Percent = int(min(100, done*100/total))
	}
	if s.emit != nil {
		s.emit(ProgressEvent, p)
	}
}

// installError says « Pas de connexion internet » when offline.
func installError(err error) error {
	if err != nil && strings.Contains(err.Error(), tools.OfflineMsg) {
		return errors.New("Pas de connexion internet")
	}
	return err
}

// SetFilmsDir chooses dir as the films folder (created if needed); the
// error says why the host refused it.
func (s *Setup) SetFilmsDir(ctx context.Context, dir string) error {
	h, err := s.hostFor(ctx)
	if err != nil {
		return err
	}
	_, err = h.SetupFilmsDir(ctx, dir)
	return err
}

// ChooseFilmsDir shows the native folder picker and sets the chosen
// folder. It returns the folder, or "" when cancelled.
func (s *Setup) ChooseFilmsDir(ctx context.Context) (string, error) {
	if s.pickDir == nil {
		return "", errors.New("sélecteur de dossier indisponible")
	}
	start := ""
	if st, err := s.State(ctx); err == nil {
		start = st.FilmsDir
	}
	dir, err := s.pickDir("Dossier des films", start)
	if err != nil {
		return "", fmt.Errorf("sélecteur de dossier : %w", err)
	}
	if dir == "" {
		return "", nil
	}
	if err := s.SetFilmsDir(ctx, dir); err != nil {
		return "", err
	}
	return dir, nil
}

// SetOpenSubtitles checks the account with OpenSubtitles and stores it, with
// the user's own API key when given ("" keeps the current one). With every
// field empty and an account already stored, it keeps that one.
func (s *Setup) SetOpenSubtitles(ctx context.Context, key, user, pass string) error {
	h, err := s.hostFor(ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(key) == "" && strings.TrimSpace(user) == "" && strings.TrimSpace(pass) == "" {
		if st, err := h.SetupState(ctx); err == nil && st.OpenSubtitles == setup.OpenSubtitlesConfigured {
			return nil
		}
	}
	return h.SetOpenSubtitles(ctx, key, user, pass)
}

// Skip is « Passer » on the OpenSubtitles screen.
func (s *Setup) Skip(ctx context.Context) error {
	h, err := s.hostFor(ctx)
	if err != nil {
		return err
	}
	return h.SkipOpenSubtitles(ctx)
}

// Finish ends the onboarding: the tools must be installed and the films
// folder usable; the OpenSubtitles account is optional.
func (s *Setup) Finish(ctx context.Context) error {
	st, err := s.State(ctx)
	if err != nil {
		return err
	}
	for _, t := range st.Tools {
		if !t.Installed {
			return fmt.Errorf("%s n'est pas installé", t.Name)
		}
	}
	if !st.FilmsDirOK {
		return errors.New("choisis d'abord le dossier des films")
	}
	h, err := s.hostFor(ctx)
	if err != nil {
		return err
	}
	return h.FinishSetup(ctx)
}

// keepAlive pings the host every period until ctx ends.
func (s *Setup) keepAlive(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if h, err := s.hostFor(ctx); err == nil {
				h.Ping(ctx)
			}
		}
	}
}
