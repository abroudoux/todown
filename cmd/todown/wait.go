package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/charmbracelet/bubbles/progress"

	"github.com/abroudoux/todown/internal/transmission"
)

// waitForDownload polls Transmission and draws a progress bar until the torrent
// is fully downloaded. Ctrl+C stops waiting; the download goes on in Transmission.
func waitForDownload(ctx context.Context, tr *transmission.Client, hash string) (transmission.Status, error) {
	bar := progress.New(progress.WithDefaultGradient(), progress.WithWidth(32))
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()

	unreachable := 0
	var last transmission.Status
	for {
		st, err := tr.Get(hash)
		switch {
		case errors.Is(err, transmission.ErrUnreachable):
			// Transmission closed or restarting: tolerate it for a while.
			unreachable++
			if unreachable > 30 {
				fmt.Println()
				return st, fmt.Errorf("Transmission ne répond plus depuis 1 minute: %w", err)
			}
		case err != nil:
			fmt.Println()
			return st, err
		default:
			unreachable = 0
			last = st
			if st.Error == 3 { // local error (disk full, permissions...)
				fmt.Println()
				return st, fmt.Errorf("Transmission: %s", st.ErrorString)
			}
			fmt.Printf("\r\033[K%s %s", bar.ViewAs(st.PercentDone), describe(st))
			if st.Done() {
				fmt.Println()
				fmt.Printf("%s téléchargement terminé: %s\n", okStyle.Render("✓"), st.Path())
				// Give Transmission a moment to rename "*.part" files.
				time.Sleep(2 * time.Second)
				return st, nil
			}
		}

		select {
		case <-ctx.Done():
			fmt.Println()
			msg := "le téléchargement continue dans Transmission"
			if last.Name != "" {
				msg += fmt.Sprintf(". Une fois fini, lance:\n  todown finish %q", last.Path())
			}
			return last, fmt.Errorf("%s", msg)
		case <-tick.C:
		}
	}
}

func describe(st transmission.Status) string {
	switch st.State {
	case 0:
		return warnStyle.Render("en pause dans Transmission")
	case 1, 2:
		return dimStyle.Render("vérification…")
	case 3:
		return dimStyle.Render("en file d'attente…")
	}
	s := fmt.Sprintf("%s/s · %d pairs", humanBytes(st.RateDown), st.Peers)
	if st.ETA >= 0 {
		s += " · reste " + (time.Duration(st.ETA) * time.Second).String()
	}
	if st.Error != 0 && st.ErrorString != "" {
		s += " · " + warnStyle.Render(st.ErrorString)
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
