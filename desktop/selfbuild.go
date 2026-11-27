package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/abroudoux/todown/internal/devbuild"
	"github.com/abroudoux/todown/internal/paths"
	"github.com/abroudoux/todown/internal/version"
)

// BuildTimeout bounds a rebuild at launch.
const BuildTimeout = 15 * time.Minute

// selfUpdate rebuilds todown when its sources changed since this build (a
// todown installed from its sources by scripts/build.sh --install, on
// macOS), then opens the new version. It returns true when the new version
// was opened: this one must quit. Any failure is notified and this version
// goes on.
func selfUpdate() bool {
	if runtime.GOOS != "darwin" || version.Fingerprint == "" {
		return false
	}
	dir := devbuild.SourceDir()
	if dir == "" {
		return false
	}
	fp, err := devbuild.Fingerprint(dir)
	if err != nil || fp == version.Fingerprint {
		return false
	}
	// One try per state of the sources: a build that fails (or does not
	// settle) is not retried at each launch.
	last := filepath.Join(paths.ConfigDir(), "selfbuild-last")
	if b, _ := os.ReadFile(last); strings.TrimSpace(string(b)) == fp {
		return false
	}
	os.WriteFile(last, []byte(fp+"\n"), 0o644)

	notify("todown se met à jour", "Le code a changé : recompilation en cours (1 à 2 minutes), todown s'ouvrira ensuite.")
	logPath := filepath.Join(paths.ConfigDir(), "build.log")
	if err := rebuild(dir, logPath); err != nil {
		notify("todown : mise à jour impossible", "La version actuelle s'ouvre. Détails : "+logPath)
		return false
	}
	if err := exec.Command("open", "-n", installedApp()).Start(); err != nil {
		return false
	}
	return true
}

func rebuild(dir, logPath string) error {
	log, err := os.Create(logPath)
	if err != nil {
		return err
	}
	defer log.Close()
	ctx, cancel := context.WithTimeout(context.Background(), BuildTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/bash", filepath.Join(dir, "scripts", "build.sh"), "--install")
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = log, log
	return cmd.Run()
}

// installedApp is where scripts/build.sh --install puts the app.
func installedApp() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Applications", "todown.app")
}

// notify shows a macOS notification.
func notify(title, msg string) {
	script := "display notification " + strconv.Quote(msg) + " with title " + strconv.Quote(title)
	_ = exec.Command("osascript", "-e", script).Run()
}
