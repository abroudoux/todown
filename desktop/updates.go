package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/abroudoux/todown/internal/update"
	"github.com/abroudoux/todown/internal/version"
)

// Events of the updates, to the main window.
const (
	// UpdateOfferEvent carries an UpdateOffer: the main window shows it.
	UpdateOfferEvent = "update:offer"
	// UpdateProgressEvent carries an UpdateProgress while downloading.
	UpdateProgressEvent = "update:progress"
)

// The automatic check runs UpdateFirstCheck after the launch, then every
// UpdateCheckEvery.
const (
	UpdateFirstCheck = 10 * time.Second
	UpdateCheckEvery = 24 * time.Hour
)

// UpdateOffer is a newer version proposed to the user.
type UpdateOffer struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
	Title   string `json:"title"` // « todown 0.2.0 est disponible »
}

// UpdateProgress is one update:progress event (bytes).
type UpdateProgress struct {
	Done  int64 `json:"done"`
	Total int64 `json:"total"`
}

// notWritableError is Install's error when the app's folder cannot be
// changed: the downloaded file (macOS) or its folder is opened for the user
// to install it by hand.
func notWritableError() error {
	if runtime.GOOS == "darwin" {
		return errors.New("Le dossier de todown n'est pas modifiable : le fichier est ouvert, glisse todown dans Applications.")
	}
	return errors.New("Le dossier de todown n'est pas modifiable : la nouvelle version est dans le dossier ouvert, remplace todown par celle-ci.")
}

// Updates is the Wails service of the updates: it checks for a newer
// published version, offers it, downloads and installs it, then relaunches
// todown.
type Updates struct {
	hc   *http.Client
	emit func(name string, data any)
	// openFile opens a file with its default app (the .dmg in the Finder).
	openFile func(path string) error
	// show brings the main window, where the offer is shown.
	show func()
	// quit closes the app (another task reuses it).
	quit func()
	// exe is this executable; install replaces it (update.Install).
	exe     string
	install func(downloaded, exe string) (func() error, error)

	mu sync.Mutex
	// offer is the release offered and not put off with « Plus tard »: the
	// main window asks for it (Pending) when it is shown, since the event
	// of an automatic check may reach no visible window.
	offer      *update.Release
	installing bool
}

// NewUpdates builds the service; quit is called once the new version is
// installed and its launch scheduled.
func NewUpdates(emit func(name string, data any), openFile func(path string) error, show func(), quit func()) *Updates {
	exe, _ := os.Executable()
	return &Updates{
		hc:       http.DefaultClient,
		emit:     emit,
		openFile: openFile,
		show:     show,
		quit:     quit,
		exe:      exe,
		install:  update.Install,
	}
}

// Check looks for a newer published version; nil when there is nothing to
// offer. Only a published version checks. The automatic check (manual
// false) is silent on errors and skips the versions put off with « Plus
// tard ». A manual check (Settings) returns its error, and shows the offer
// in the main window.
func (u *Updates) Check(ctx context.Context, manual bool) (*UpdateOffer, error) {
	current := version.Version
	if !version.IsRelease(current) {
		return nil, nil
	}
	r, err := update.Latest(ctx, u.hc)
	if err != nil {
		if manual {
			return nil, fmt.Errorf("recherche de mise à jour impossible : %w", err)
		}
		log.Printf("recherche de mise à jour : %v", err)
		return nil, nil
	}
	if !update.Offer(current, r, manual) {
		return nil, nil
	}
	u.mu.Lock()
	u.offer = &r
	u.mu.Unlock()
	o := offerOf(r)
	if manual {
		u.present(o)
		if u.show != nil {
			u.show()
		}
	}
	return o, nil
}

func offerOf(r update.Release) *UpdateOffer {
	return &UpdateOffer{Version: r.Version, Notes: r.Notes, Title: "todown " + r.Version + " est disponible"}
}

// Pending is the offer waiting for an answer, nil when there is none or it
// was put off with « Plus tard ». The main window asks for it when it is
// loaded, shown or focused.
func (u *Updates) Pending() *UpdateOffer {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.offer == nil {
		return nil
	}
	return offerOf(*u.offer)
}

func (u *Updates) present(o *UpdateOffer) {
	if u.emit != nil {
		u.emit(UpdateOfferEvent, *o)
	}
}

// check is the automatic check: an offer goes to the main window.
func (u *Updates) check(ctx context.Context) {
	if o, _ := u.Check(ctx, false); o != nil {
		u.present(o)
	}
}

// watch runs the automatic check first after launch, then every every.
func (u *Updates) watch(ctx context.Context, first, every time.Duration) {
	t := time.NewTimer(first)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		u.check(ctx)
		t.Reset(every)
	}
}

// Later is « Plus tard »: the automatic check no longer offers version,
// and it is no longer pending.
func (u *Updates) Later(version string) error {
	if err := update.Skip(version); err != nil {
		return err
	}
	u.mu.Lock()
	if u.offer != nil && u.offer.Version == version {
		u.offer = nil
	}
	u.mu.Unlock()
	return nil
}

// Install is « Mettre à jour »: it downloads the offered version (progress
// as update:progress events), installs it, schedules its launch and quits.
func (u *Updates) Install(ctx context.Context) error {
	u.mu.Lock()
	offer := u.offer
	busy := u.installing
	if offer != nil && !busy {
		u.installing = true
	}
	u.mu.Unlock()
	if busy {
		return errors.New("mise à jour déjà en cours")
	}
	if offer == nil {
		return errors.New("aucune mise à jour à installer")
	}
	defer func() {
		u.mu.Lock()
		u.installing = false
		u.mu.Unlock()
	}()
	dir, err := downloadDir(u.exe)
	if err != nil {
		return fmt.Errorf("téléchargement impossible : %w", err)
	}
	path, err := update.Download(ctx, u.hc, *offer, dir, func(done, total int64) {
		if u.emit != nil {
			u.emit(UpdateProgressEvent, UpdateProgress{Done: done, Total: total})
		}
	})
	if err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	relaunch, err := u.install(path, u.exe)
	if errors.Is(err, update.ErrNotWritable) {
		// The file stays for the user to install it by hand.
		open := path
		if runtime.GOOS != "darwin" {
			open = dir
		}
		if u.openFile != nil {
			_ = u.openFile(open)
		}
		return notWritableError()
	}
	_ = os.RemoveAll(dir)
	if err != nil {
		return err
	}
	if err := relaunch(); err != nil {
		return err
	}
	u.quit()
	return nil
}

// downloadDir is a new folder next to the app when possible (same volume:
// the install is then a rename), else in the temporary folder.
func downloadDir(exe string) (string, error) {
	if exe != "" {
		if d, err := os.MkdirTemp(filepath.Dir(update.Target(exe)), ".todown-update-"); err == nil {
			return d, nil
		}
	}
	return os.MkdirTemp("", "todown-update-")
}
