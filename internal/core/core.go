// Package core is what todown does, shared by the CLI and the desktop app:
// resolve a Letterboxd link, add a film or a whole list, follow the
// downloads, and turn each finished one into an .mkv with FR/EN subtitles.
//
// A Core built with an engine is the host: it adds torrents to that engine
// and Run follows them. A Core built without one (another process hosts the
// embedded engine) only queues the jobs; the host's Run adds them.
package core

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/engine"
	"github.com/abroudoux/todown/internal/paths"
)

const (
	// DefaultUploadKBps caps the upload of each torrent while it downloads.
	DefaultUploadKBps = 20
	// minFreeBytes is kept free on the destination disk by list imports.
	minFreeBytes = 10 << 30
	pollEvery    = 30 * time.Second
)

// sameDisk is paths.SameDisk, replaced by tests.
var sameDisk = paths.SameDisk

// ErrNoEngine means the call needs the torrent engine, which lives in
// another process.
var ErrNoEngine = errors.New("le moteur torrent tourne dans un autre processus : action impossible d'ici")

// Core is todown's business logic.
type Core struct {
	mu  sync.Mutex // guards cfg
	cfg config.Config
	eng engine.Engine // nil: not the host, jobs are only queued

	// HTTP is used for Letterboxd, YTS and OpenSubtitles.
	HTTP *http.Client
	// Logf receives progress and log lines (nothing by default).
	Logf func(format string, args ...any)
	// Notify shows a desktop notification (the OS one by default).
	Notify func(title, msg string)
	// ExitWhenIdle makes Run return once nothing is left to follow.
	ExitWhenIdle bool
	// PollEvery is how often Run looks at the downloads.
	PollEvery time.Duration
	// UploadKBps caps each torrent's upload while downloading (0 = none).
	UploadKBps int

	finish  func(ctx context.Context, f Film) (string, error) // seam for tests
	awake   awaker
	minFree int64
	kick    chan struct{}

	afterList func() // test seam: runs after step reads the queue

	// Torrents being analysed (OpenTorrent), by hash: in the engine but
	// not downloads yet.
	tmu           sync.Mutex
	sessions      map[string]*torrentSession
	metaWait      time.Duration // how long the metadata files are waited for
	metaPollEvery time.Duration
	analyses      sync.WaitGroup // background analyses running

	// Run's state.
	unreachableSince time.Time
	lastPaused       atomic.Bool // global pause last applied to the engine
}

// New builds a Core. eng may be nil when the engine lives in another
// process (see the package documentation).
func New(cfg config.Config, eng engine.Engine) *Core {
	c := &Core{
		cfg:        cfg,
		eng:        eng,
		HTTP:       &http.Client{Timeout: 30 * time.Second},
		Logf:       func(string, ...any) {},
		Notify:     notify,
		PollEvery:  pollEvery,
		UploadKBps: DefaultUploadKBps,
		minFree:    minFreeBytes,
		kick:       make(chan struct{}, 1),

		sessions:      map[string]*torrentSession{},
		metaWait:      metaWait,
		metaPollEvery: metaPollEvery,
	}
	c.finish = c.Finish
	c.awake = &keepAwake{logf: c.logf}
	return c
}

// Engine is the torrent engine of this Core, nil when it is not the host.
func (c *Core) Engine() engine.Engine { return c.eng }

func (c *Core) logf(format string, args ...any) { c.Logf(format, args...) }

// filmsDir is the default folder of the films.
func (c *Core) filmsDir() string {
	c.mu.Lock()
	dir := c.cfg.FilmsDir
	c.mu.Unlock()
	if dir != "" {
		return dir
	}
	return config.FilmsDir()
}

func (c *Core) engineName() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.EngineName()
}

// FilmsDir is the default folder of the films.
func (c *Core) FilmsDir() string { return c.filmsDir() }

// SetFilmsDir changes (and saves) the default folder of the films.
func (c *Core) SetFilmsDir(dir string) error {
	if err := config.SetFilmsDir(dir); err != nil {
		return err
	}
	dir = config.Load().FilmsDir
	c.mu.Lock()
	c.cfg.FilmsDir = dir
	c.mu.Unlock()
	return nil
}

// wake makes Run look at the downloads now.
func (c *Core) wake() {
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

// downloadsDir is where the raw files of films going to outDir are
// downloaded: a hidden folder out of the films folder, removed once the mkv
// is made. By default paths.DownloadsDir(); when outDir is on another disk
// (an external drive), <outDir>/.todown-downloads, so the download fills
// that disk and not the system one. TODOWN_DOWNLOAD_DIR overrides it.
func downloadsDir(outDir string) string {
	if d := os.Getenv("TODOWN_DOWNLOAD_DIR"); d != "" {
		return d
	}
	def := paths.DownloadsDir()
	if outDir == "" || sameDisk(outDir, def) {
		return def
	}
	return filepath.Join(outDir, ".todown-downloads")
}

// torrentsDir keeps the .torrent files of the queued films, so the host can
// add them to its engine.
func torrentsDir() string { return filepath.Join(paths.StateDir(), "torrents") }

func firstLine(err error) string {
	s, _, _ := strings.Cut(err.Error(), "\n")
	return s
}

func sanitize(name string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '-'
		}
		return r
	}, name)
}

func unreachable(err error) bool { return errors.Is(err, engine.ErrUnreachable) }

func filmLabel(title string, year int) string {
	if year > 0 {
		return fmt.Sprintf("%s (%d)", title, year)
	}
	return title
}
