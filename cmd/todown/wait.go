package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/charmbracelet/bubbles/progress"

	"github.com/abroudoux/todown/internal/engine"
)

// waitForDownload polls the engine and draws a progress bar until the
// torrent is fully downloaded. Ctrl+C stops waiting.
func waitForDownload(ctx context.Context, eng engine.Engine, hash string) (engine.Torrent, error) {
	bar := progress.New(progress.WithDefaultGradient(), progress.WithWidth(32))
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()

	unreachable := 0
	var last engine.Torrent
	for {
		t, err := eng.Get(hash)
		switch {
		case errors.Is(err, engine.ErrUnreachable):
			// Transmission closed or restarting: tolerate it for a while.
			unreachable++
			if unreachable > 30 {
				fmt.Println()
				return t, fmt.Errorf("le moteur torrent ne répond plus depuis 1 minute: %w", err)
			}
		case err != nil:
			fmt.Println()
			return t, err
		default:
			unreachable = 0
			last = t
			if t.State == engine.Error { // local error (disk full, permissions...)
				fmt.Println()
				return t, fmt.Errorf("moteur torrent: %s", t.Error)
			}
			fmt.Printf("\r\033[K%s %s", bar.ViewAs(t.Progress), describe(t))
			if t.State == engine.Done {
				fmt.Println()
				fmt.Printf("%s téléchargement terminé: %s\n", okStyle.Render("✓"), t.Path)
				// Give Transmission a moment to rename "*.part" files.
				time.Sleep(2 * time.Second)
				return t, nil
			}
		}

		select {
		case <-ctx.Done():
			fmt.Println()
			return last, ctx.Err()
		case <-tick.C:
		}
	}
}

func describe(t engine.Torrent) string {
	switch t.State {
	case engine.Paused:
		return warnStyle.Render("en pause")
	case engine.Checking:
		return dimStyle.Render("vérification…")
	case engine.Queued:
		return dimStyle.Render("en file d'attente…")
	}
	s := fmt.Sprintf("%s/s · %d pairs", humanBytes(t.Down), t.Seeders)
	if t.ETA >= 0 {
		s += " · reste " + (time.Duration(t.ETA) * time.Second).String()
	}
	if t.Error != "" {
		s += " · " + warnStyle.Render(t.Error)
	}
	return dimStyle.Render(s)
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d o", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %co", float64(n)/float64(div), "KMGTPE"[exp])
}
