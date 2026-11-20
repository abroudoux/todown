package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/progress"

	"github.com/abroudoux/todown/internal/client"
	"github.com/abroudoux/todown/internal/core"
)

// waitForFilm (todown -w) shows the progress of the film hash, as the host
// reports it, until its mkv is made. Ctrl+C only stops waiting: the host
// goes on in the background.
func waitForFilm(ctx context.Context, cl *client.Client, hash string) error {
	bar := progress.New(progress.WithDefaultGradient(), progress.WithWidth(32))
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	hash = strings.ToLower(hash)

	unreachable, converting := 0, false
	for {
		s, err := cl.Status(ctx)
		switch {
		case ctx.Err() != nil:
		case err != nil:
			unreachable++
			if unreachable > 30 {
				fmt.Println()
				return fmt.Errorf("l'hôte todown ne répond plus depuis 1 minute: %w", err)
			}
		default:
			unreachable = 0
			d, ok := find(s, hash)
			switch {
			case !ok:
				fmt.Println()
				return errors.New("film retiré de todown")
			case d.Job != nil && d.Job.State == "done":
				fmt.Printf("\r\033[K%s film prêt: %s\n", okStyle.Render("✓"), d.Job.Output)
				return nil
			case d.Job != nil && d.Job.State == "failed":
				fmt.Println()
				return errors.New(d.Job.Error)
			case d.Job != nil && d.Job.State == "quota":
				fmt.Println()
				fmt.Printf("%s %s: le .mkv sera créé automatiquement plus tard\n", warnStyle.Render("!"), d.Job.Error)
				return nil
			case d.Job != nil && d.Job.State == "processing":
				if !converting {
					converting = true
					fmt.Printf("\r\033[K%s téléchargement terminé, création du .mkv sous-titré…", okStyle.Render("✓"))
				}
			case d.State == "error":
				fmt.Println()
				return fmt.Errorf("moteur torrent: %s", d.Error)
			default:
				fmt.Printf("\r\033[K%s %s", bar.ViewAs(d.Progress), describe(d))
			}
		}

		select {
		case <-ctx.Done():
			fmt.Println()
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func find(s core.APIStatus, hash string) (core.APIDownload, bool) {
	for _, d := range s.Downloads {
		if d.Hash == hash {
			return d, true
		}
	}
	return core.APIDownload{}, false
}

func describe(d core.APIDownload) string {
	switch d.State {
	case "paused":
		return warnStyle.Render("en pause")
	case "checking":
		return dimStyle.Render("vérification…")
	case "queued":
		return dimStyle.Render("en file d'attente…")
	}
	s := fmt.Sprintf("%s/s · %d pairs", humanBytes(d.Down), d.Seeders)
	if d.ETA >= 0 {
		s += " · reste " + (time.Duration(d.ETA) * time.Second).String()
	}
	if d.Error != "" {
		s += " · " + warnStyle.Render(d.Error)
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
