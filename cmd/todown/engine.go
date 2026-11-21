package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/core"
	"github.com/abroudoux/todown/internal/engine"
	"github.com/abroudoux/todown/internal/paths"
	"github.com/abroudoux/todown/internal/secrets"
	"github.com/abroudoux/todown/internal/transmission"
)

// openHost builds the Core of the host process (todown __serve) with the
// configured engine; the caller holds the single-instance lock, taken
// before the embedded engine is opened (it lives in one process only).
// Transmission is not started from here: a client starts it before asking
// for a download (ensureEngine), and the host retries while it is down.
// done closes the engine.
func openHost() (c *core.Core, done func(), err error) {
	cfg := config.Load()
	var eng engine.Engine
	switch cfg.EngineName() {
	case config.EngineTransmission:
		if eng, err = transmissionEngine(false); err != nil {
			return nil, nil, err
		}
	default:
		if eng, err = engine.NewEmbedded(filepath.Join(paths.DataDir(), "engine")); err != nil {
			return nil, nil, err
		}
	}
	c = core.New(cfg, eng)
	return c, func() { eng.Close() }, nil
}

// ensureEngine starts transmission-daemon when it is the configured engine
// and does not answer, before a download is asked to the host (todown did
// so before the host existed). Nothing to do with the embedded engine.
func ensureEngine() error {
	if config.Load().EngineName() != config.EngineTransmission {
		return nil
	}
	e, err := transmissionEngine(true)
	if err != nil {
		return err
	}
	return e.Close()
}

func newTransmission(timeout time.Duration) *transmission.Client {
	url, user, pass := transmissionSettings()
	tr := transmission.New(&http.Client{Timeout: timeout}, url)
	tr.User, tr.Password = user, pass
	return tr
}

// transmissionSettings: address and login of transmission-daemon. The
// environment wins, then what was taken over from an older todown (config
// and secrets), then the local default.
func transmissionSettings() (url, user, pass string) {
	url = os.Getenv("TRANSMISSION_URL")
	if url == "" {
		url = config.Load().TransmissionURL
	}
	if url == "" {
		url = transmission.DefaultURL
	}
	user, pass = os.Getenv("TRANSMISSION_USER"), os.Getenv("TRANSMISSION_PASS")
	if user == "" && pass == "" {
		user, pass = secrets.Transmission()
	}
	return url, user, pass
}

// transmissionEngine connects to transmission-daemon. If it does not answer
// and start is set, it starts the Homebrew service and retries for a few
// seconds; otherwise the engine is returned anyway and its calls fail with
// engine.ErrUnreachable until the daemon runs.
func transmissionEngine(start bool) (engine.Engine, error) {
	tr := newTransmission(10 * time.Second)
	e, err := engine.NewTransmission(tr)
	if !errors.Is(err, engine.ErrUnreachable) {
		return e, err
	}
	if !start {
		return engine.WrapTransmission(tr), nil
	}
	if err := startDaemon(); err != nil {
		return nil, fmt.Errorf("%w; démarrage de transmission-daemon impossible: %v", engine.ErrUnreachable, err)
	}
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		time.Sleep(500 * time.Millisecond)
		if e, err = engine.NewTransmission(tr); !errors.Is(err, engine.ErrUnreachable) {
			return e, err
		}
	}
	return nil, fmt.Errorf("%w: transmission-daemon ne répond pas", err)
}

// startDaemon starts transmission-daemon through `brew services` (macOS).
func startDaemon() error {
	if runtime.GOOS != "darwin" {
		return errors.New("lance transmission-daemon, ou passe au moteur intégré: todown config engine embedded")
	}
	brew, err := exec.LookPath("brew")
	if err != nil {
		brew = "/opt/homebrew/bin/brew"
	}
	out, err := exec.Command(brew, "services", "start", "transmission-cli").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v %s (installe-le avec: brew install transmission-cli)", err, strings.TrimSpace(string(out)))
	}
	return nil
}
