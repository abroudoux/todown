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
	"github.com/abroudoux/todown/internal/transmission"
)

// openCore builds the Core of a command with the configured engine.
//
//   - host: this process hosts the downloads (the caller holds the watcher
//     lock). The embedded engine lives in one process only: without host it
//     is not opened and the films are queued for the background watcher.
//   - start: with Transmission, start the daemon when it does not answer.
//
// done closes the engine.
func openCore(host, start bool) (c *core.Core, done func(), err error) {
	cfg := config.Load()
	var eng engine.Engine
	switch cfg.EngineName() {
	case config.EngineTransmission:
		if !host && !start {
			// Reading the state: answer fast, leave the daemon's settings alone.
			eng = engine.WrapTransmission(newTransmission(3 * time.Second))
		} else if eng, err = transmissionEngine(start); err != nil {
			return nil, nil, err
		}
	default:
		if host {
			if eng, err = engine.NewEmbedded(filepath.Join(paths.DataDir(), "engine")); err != nil {
				return nil, nil, err
			}
		}
	}
	c = core.New(cfg, eng)
	c.Logf = func(format string, args ...any) { fmt.Printf(format+"\n", args...) }
	return c, func() {
		if eng != nil {
			eng.Close()
		}
	}, nil
}

func newTransmission(timeout time.Duration) *transmission.Client {
	rpcURL := os.Getenv("TRANSMISSION_URL")
	if rpcURL == "" {
		rpcURL = transmission.DefaultURL
	}
	tr := transmission.New(&http.Client{Timeout: timeout}, rpcURL)
	tr.User = os.Getenv("TRANSMISSION_USER")
	tr.Password = os.Getenv("TRANSMISSION_PASS")
	return tr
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
