package uninstall

import (
	"context"
	"errors"
	"time"

	"github.com/abroudoux/todown/internal/core"
)

// Host is the running todown host, as the uninstall needs it (satisfied by
// *client.Client).
type Host interface {
	Status(ctx context.Context) (core.APIStatus, error)
	Delete(ctx context.Context, hashes ...string) (core.DeleteResult, error)
	Shutdown(ctx context.Context) error
}

// How often StopDownloads checks that the removal is over, and how long it
// waits at most. Variables so the tests do not wait.
var (
	StopPoll  = time.Second
	StopLimit = 2 * time.Minute
)

// StopDownloads removes every unfinished download from todown (the host
// keeps the .mkv and erases the raw files), waits until they are gone, then
// stops the host. A film being converted to .mkv is never interrupted: it
// returns an error and removes nothing.
func StopDownloads(ctx context.Context, h Host) error {
	st, err := h.Status(ctx)
	if err != nil {
		return err
	}
	var hashes []string
	for _, d := range st.Downloads {
		if d.Job == nil || d.Job.State == "done" {
			continue
		}
		if d.Job.State == "processing" {
			return errors.New("Un film est en cours de conversion : réessaie dans quelques minutes.")
		}
		hashes = append(hashes, d.Hash)
	}
	if len(hashes) > 0 {
		res, err := h.Delete(ctx, hashes...)
		if err != nil {
			return err
		}
		if len(res.Errors) > 0 {
			return errors.New(res.Errors[0])
		}
		if err := waitGone(ctx, h, hashes); err != nil {
			return err
		}
	}
	return h.Shutdown(ctx)
}

// waitGone polls the host until none of hashes is listed any more.
func waitGone(ctx context.Context, h Host, hashes []string) error {
	gone := errors.New("Les téléchargements n'ont pas pu être arrêtés à temps.")
	deadline := time.Now().Add(StopLimit)
	for {
		st, err := h.Status(ctx)
		if err != nil {
			return err
		}
		listed := false
		for _, d := range st.Downloads {
			for _, hash := range hashes {
				if d.Hash == hash {
					listed = true
				}
			}
		}
		if !listed {
			return nil
		}
		if time.Now().After(deadline) {
			return gone
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(StopPoll):
		}
	}
}
