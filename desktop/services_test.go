package main

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/abroudoux/todown/internal/core"
	"github.com/abroudoux/todown/internal/setup"
	"github.com/abroudoux/todown/internal/tools"
)

// fakeHost is the host's setup API, in memory.
type fakeHost struct {
	mu          sync.Mutex
	state       setup.SetupState
	installErr  error
	dirErr      error
	finished    bool
	skipped     bool
	pings       int
	reinstalled bool
	running     string // engine of the running host ("" = state.Engine)
	downloads   []core.APIDownload
	deleted     []string
	shutdown    bool
}

func (f *fakeHost) Status(context.Context) (core.APIStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	run := f.running
	if run == "" {
		run = f.state.Engine
	}
	return core.APIStatus{Engine: run, EngineConfigured: f.state.Engine, Downloads: f.downloads}, nil
}

func (f *fakeHost) Delete(_ context.Context, hashes ...string) (core.DeleteResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, hashes...)
	f.downloads = nil
	return core.DeleteResult{Deleted: len(hashes)}, nil
}

func (f *fakeHost) Shutdown(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shutdown = true
	return nil
}

func (f *fakeHost) SetupState(context.Context) (setup.SetupState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state, nil
}

func (f *fakeHost) InstallMissing(_ context.Context, progress func(string, int64, int64)) error {
	if f.installErr != nil {
		return f.installErr
	}
	progress("ffmpeg", 50, 200)
	progress("ffmpeg", 200, 200)
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.state.Tools {
		f.state.Tools[i].Installed = true
	}
	return nil
}

func (f *fakeHost) SetupFilmsDir(_ context.Context, dir string) (string, error) {
	if f.dirErr != nil {
		return "", f.dirErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state.FilmsDir, f.state.FilmsDirOK = dir, true
	return dir, nil
}

func (f *fakeHost) SetOpenSubtitles(_ context.Context, _, user, pass string) error {
	if pass != "bon" {
		return errors.New("identifiant ou mot de passe OpenSubtitles incorrect")
	}
	f.state.OpenSubtitles = setup.OpenSubtitlesConfigured
	return nil
}

func (f *fakeHost) SkipOpenSubtitles(context.Context) error {
	f.skipped = true
	f.state.OpenSubtitles = setup.OpenSubtitlesSkipped
	return nil
}

func (f *fakeHost) FinishSetup(context.Context) error {
	f.finished = true
	f.state.Done = true
	return nil
}

func (f *fakeHost) ClearOpenSubtitles(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state.OpenSubtitles, f.state.OpenSubtitlesUser = setup.OpenSubtitlesMissing, ""
	return nil
}

func (f *fakeHost) ClearAPIKey(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state.PersonalAPIKey = false
	return nil
}

func (f *fakeHost) SetEngine(_ context.Context, engine string) error {
	if engine != "embedded" && engine != "transmission" {
		return errors.New("moteur inconnu : " + engine)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state.Engine = engine
	return nil
}

func (f *fakeHost) ReinstallTools(_ context.Context, progress func(string, int64, int64)) error {
	if f.installErr != nil {
		return f.installErr
	}
	f.reinstalled = true
	progress("ffmpeg", 100, 100)
	return nil
}

func (f *fakeHost) Ping(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pings++
	return nil
}

// fresh is a first launch: ffmpeg missing, no films folder, no account.
func fresh() *fakeHost {
	return &fakeHost{state: setup.SetupState{
		Tools: []tools.Check{
			{Name: "ffmpeg", Installable: true},
			{Name: "ffprobe", Installed: true, Installable: true},
		},
		FilmsDir:        "/home/films",
		DefaultFilmsDir: "/home/Movies/todown",
		OpenSubtitles:   setup.OpenSubtitlesMissing,
	}}
}

func newSetup(h *fakeHost) (*Setup, *[]Progress) {
	var events []Progress
	s := &Setup{
		connect: func(context.Context) (setupHost, error) { return h, nil },
		emit: func(name string, data any) {
			if name == ProgressEvent {
				events = append(events, data.(Progress))
			}
		},
	}
	return s, &events
}

func TestFinishNeedsToolsAndFilmsDir(t *testing.T) {
	ctx := context.Background()
	h := fresh()
	s, _ := newSetup(h)

	if err := s.Finish(ctx); err == nil || !strings.Contains(err.Error(), "ffmpeg") {
		t.Fatalf("Finish sans ffmpeg: %v", err)
	}
	if err := s.InstallMissing(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Finish(ctx); err == nil || !strings.Contains(err.Error(), "dossier") {
		t.Fatalf("Finish sans dossier des films: %v", err)
	}
	if h.finished {
		t.Fatal("l'hôte ne doit pas être appelé tant que l'état est incomplet")
	}
	if err := s.SetFilmsDir(ctx, "/home/Movies/todown"); err != nil {
		t.Fatal(err)
	}

	// The OpenSubtitles account is optional: neither set nor skipped.
	if err := s.Finish(ctx); err != nil {
		t.Fatalf("Finish sans compte OpenSubtitles: %v", err)
	}
	if !h.finished || h.skipped {
		t.Fatalf("finished=%v skipped=%v", h.finished, h.skipped)
	}
	st, err := s.State(ctx)
	if err != nil || !st.Done {
		t.Fatalf("State après Finish: %+v %v", st, err)
	}
}

func TestStateTools(t *testing.T) {
	ctx := context.Background()
	h := fresh()
	s, _ := newSetup(h)
	st, err := s.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.ToolsReady || !st.CanInstall || st.ToolsMessage != "" || st.CanFinish {
		t.Fatalf("état: %+v", st)
	}
	if st.Tools[0].Label != "à installer" || st.Tools[1].Label != "installé ✓" ||
		st.Tools[0].Status != ToolMissing || st.Tools[1].Status != ToolInstalled {
		t.Fatalf("lignes: %+v", st.Tools)
	}

	// ffmpeg is missing and not published yet for this platform.
	h.state.Tools[0].Installable = false
	st, _ = s.State(ctx)
	m := tools.ManualInstall(runtime.GOOS)
	want := "ffmpeg ne peut pas encore être installé automatiquement. " + m.Steps
	if st.CanInstall || st.ToolsMessage != want || st.ToolsCommand != m.Command || st.ToolsAfter != m.After || st.Tools[0].Status != ToolUnavailable {
		t.Fatalf("CanInstall=%v message=%q", st.CanInstall, st.ToolsMessage)
	}
	h.state.Tools[1].Installed = false
	h.state.Tools[1].Installable = false
	st, _ = s.State(ctx)
	if !strings.HasPrefix(st.ToolsMessage, "ffmpeg et ffprobe ne peuvent pas encore être installés") || st.ToolsCommand == "" {
		t.Fatalf("message: %q", st.ToolsMessage)
	}
}

func TestStateProposesFilmsDir(t *testing.T) {
	ctx := context.Background()
	h := fresh()
	s, _ := newSetup(h)
	// No usable folder yet: the default one in the videos folder.
	if st, _ := s.State(ctx); st.FilmsDir != "/home/Movies/todown" || st.FilmsDirOK {
		t.Fatalf("proposition: %+v", st)
	}
	// An existing folder (e.g. set up by the CLI) is kept.
	h.state.FilmsDirOK = true
	if st, _ := s.State(ctx); st.FilmsDir != "/home/films" || !st.FilmsDirOK || st.FilmsDirError != "" {
		t.Fatalf("dossier existant: %+v", st)
	}
	// The chosen folder is on an unplugged disk: shown with why, not
	// silently replaced by the default.
	h.state.FilmsDir, h.state.FilmsDirOK = "/Volumes/Disque/films", false
	h.state.FilmsDirError = "dossier des films introuvable : /Volumes/Disque/films (disque débranché ?)"
	if st, _ := s.State(ctx); st.FilmsDir != "/Volumes/Disque/films" || st.FilmsDirOK || st.FilmsDirError != h.state.FilmsDirError {
		t.Fatalf("dossier débranché: %+v", st)
	}
}

func TestInstallMissingEmitsProgress(t *testing.T) {
	ctx := context.Background()
	h := fresh()
	s, events := newSetup(h)
	if err := s.InstallMissing(ctx); err != nil {
		t.Fatal(err)
	}
	if len(*events) != 2 || (*events)[0] != (Progress{Tool: "ffmpeg", Done: 50, Total: 200, Percent: 25}) || (*events)[1].Percent != 100 {
		t.Fatalf("évènements: %+v", *events)
	}
	if st, _ := s.State(ctx); !st.ToolsReady {
		t.Fatalf("outils après installation: %+v", st.Tools)
	}
}

func TestInstallMissingOffline(t *testing.T) {
	h := fresh()
	h.installErr = errors.New("ffmpeg : " + tools.OfflineMsg + " (dial tcp: connection refused)")
	s, _ := newSetup(h)
	err := s.InstallMissing(context.Background())
	if err == nil || err.Error() != "Pas de connexion internet" {
		t.Fatalf("erreur: %v", err)
	}
	h.installErr = errors.New("ffmpeg : empreinte SHA-256 incorrecte, fichier refusé")
	if err := s.InstallMissing(context.Background()); err == nil || err.Error() != h.installErr.Error() {
		t.Fatalf("erreur: %v", err)
	}
}

func TestChooseFilmsDir(t *testing.T) {
	ctx := context.Background()
	h := fresh()
	s, _ := newSetup(h)
	picked := ""
	s.pickDir = func(title, start string) (string, error) { return picked, nil }

	// Cancelled: nothing changes.
	if dir, err := s.ChooseFilmsDir(ctx); err != nil || dir != "" || h.state.FilmsDirOK {
		t.Fatalf("annulé: %q %v", dir, err)
	}
	// Refused by the host (ValidateFilmsDir): its message, folder unchanged.
	picked = "/lecture-seule"
	h.dirErr = errors.New("dossier pas inscriptible : /lecture-seule")
	if _, err := s.ChooseFilmsDir(ctx); err == nil || err.Error() != h.dirErr.Error() || h.state.FilmsDirOK {
		t.Fatalf("dossier invalide: %v", err)
	}
	h.dirErr = nil
	picked = "/Volumes/Disque/films"
	if dir, err := s.ChooseFilmsDir(ctx); err != nil || dir != picked || h.state.FilmsDir != picked {
		t.Fatalf("choisi: %q %v", dir, err)
	}
}

func TestOpenSubtitlesOptional(t *testing.T) {
	ctx := context.Background()
	h := fresh()
	s, _ := newSetup(h)
	if err := s.SetOpenSubtitles(ctx, "", "moi", "faux"); err == nil {
		t.Fatal("mauvais mot de passe accepté")
	}
	// Empty fields without an account: checked by the host (refused).
	if err := s.SetOpenSubtitles(ctx, "", "", ""); err == nil {
		t.Fatal("champs vides acceptés sans compte")
	}
	// Empty fields with an account already stored: keep it and go on.
	h.state.OpenSubtitles = setup.OpenSubtitlesConfigured
	if err := s.SetOpenSubtitles(ctx, "", " ", ""); err != nil {
		t.Fatalf("compte déjà configuré, champs vides: %v", err)
	}
	h.state.OpenSubtitles = setup.OpenSubtitlesMissing
	if err := s.Skip(ctx); err != nil || !h.skipped {
		t.Fatalf("Passer: %v", err)
	}
	if err := s.SetOpenSubtitles(ctx, "", "moi", "bon"); err != nil {
		t.Fatal(err)
	}
}

func TestConnectErrorIsReported(t *testing.T) {
	s := &Setup{connect: func(context.Context) (setupHost, error) {
		return nil, errors.New("l'hôte todown n'a pas démarré")
	}}
	if _, err := s.State(context.Background()); err == nil || !strings.Contains(err.Error(), "n'a pas démarré") {
		t.Fatalf("erreur: %v", err)
	}
}

func TestKeepAlivePings(t *testing.T) {
	h := fresh()
	s, _ := newSetup(h)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.keepAlive(ctx, 5*time.Millisecond); close(done) }()
	time.Sleep(60 * time.Millisecond)
	cancel()
	<-done
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pings < 2 {
		t.Fatalf("pings: %d", h.pings)
	}
}
