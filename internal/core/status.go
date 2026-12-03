package core

import (
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/engine"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/opensubtitles"
)

// Status is the list of downloads with their live progress.
func (c *Core) Status() (APIStatus, error) {
	all, err := jobs.List()
	if err != nil {
		return APIStatus{}, err
	}
	var list []jobs.Job
	for _, j := range all {
		if j.State != jobs.Removing {
			list = append(list, j)
		}
	}
	s := APIStatus{Downloads: []APIDownload{}, OutDir: c.filmsDir(), Paused: jobs.Paused(), Watcher: WatcherRunning(), Engine: c.engineName(), EngineConfigured: config.Load().EngineName()}
	s.SubtitlesReady = opensubtitles.HasAPIKey()

	byHash := map[string]jobs.Job{}
	for _, j := range list {
		byHash[strings.ToLower(j.Hash)] = j
	}

	var torrents []engine.Torrent
	if c.eng != nil {
		torrents, err = c.eng.List()
		s.Transmission = err == nil
	}
	seen := map[string]bool{}

	sort.Slice(torrents, func(a, b int) bool { return torrents[a].Added.After(torrents[b].Added) })
	for _, t := range torrents {
		h := strings.ToLower(t.Hash)
		if c.analysing(h) {
			continue // an opened .torrent, not a download yet
		}
		seen[h] = true
		d := APIDownload{
			Hash: h, Name: t.Name, State: torrentState(t), Progress: t.Progress,
			Size: t.Size, Left: t.Left, Down: t.Down, Up: t.Up, ETA: t.ETA,
			Peers: t.Peers, Seeders: t.Seeders, Error: t.Error,
			Path: t.Path, Added: t.Added.Unix(),
		}
		if t.State != engine.Error {
			d.Error = ""
		}
		if j, ok := byHash[h]; ok {
			d.Name = j.Name()
			d.Job = jobInfo(j)
		}
		s.Down += t.Down
		s.Up += t.Up
		switch t.State {
		case engine.Done:
		case engine.Paused:
			s.CanResumeAll = true
		default:
			s.CanPauseAll = true
		}
		s.Downloads = append(s.Downloads, d)
	}

	// todown jobs whose torrent is not in the engine (removed, engine
	// offline, or queued for the host).
	for i := len(list) - 1; i >= 0; i-- {
		j := list[i]
		h := strings.ToLower(j.Hash)
		if seen[h] {
			continue
		}
		d := APIDownload{Hash: h, Name: j.Name(), State: "removed", Added: j.Added.Unix(), Job: jobInfo(j)}
		if c.eng == nil && j.State == jobs.Pending {
			d.State = "queued"
		}
		if j.State == jobs.Done || j.State == jobs.Running {
			d.Progress = 1
		}
		s.Downloads = append(s.Downloads, d)
	}
	switch {
	case s.CanPauseAll:
		s.AllAction = "pause"
	case s.CanResumeAll || s.Paused:
		s.AllAction = "resume"
	}
	return s, nil
}

// WatcherRunning reports whether a host holds the single-instance lock.
func WatcherRunning() bool {
	release, ok, err := jobs.TryLockWatcher()
	if err != nil {
		return false
	}
	if ok {
		release()
		return false
	}
	return true
}

func jobInfo(j jobs.Job) *APIJobInfo {
	info := &APIJobInfo{Output: j.Output, Error: j.Error}
	switch j.State {
	case jobs.Done:
		info.State = "done"
	case jobs.Failed:
		info.State = "failed"
	case jobs.Running:
		info.State = "processing"
	default:
		info.State = "pending"
		if !j.RetryAt.IsZero() && time.Now().Before(j.RetryAt) {
			info.State = "quota" // subtitles wait for the OpenSubtitles quota
		}
	}
	return info
}

func torrentState(t engine.Torrent) string {
	switch t.State {
	case engine.Error:
		return "error"
	case engine.Done:
		return "finished"
	case engine.Paused:
		return "paused"
	case engine.Checking:
		return "checking"
	case engine.Queued:
		return "queued"
	}
	return "downloading"
}

// PauseAll pauses (or resumes) every unfinished download and remembers it.
// Without the engine, the host applies it on its next pass.
func (c *Core) PauseAll(pause bool) error {
	if c.eng != nil {
		if err := c.applyPause(pause); err != nil {
			return err
		}
	}
	if err := jobs.SetPaused(pause); err != nil {
		return err
	}
	if c.eng != nil {
		c.lastPaused.Store(pause)
	}
	return nil
}

// Pause pauses or resumes one download.
func (c *Core) Pause(hash string, pause bool) error {
	if c.eng == nil {
		return ErrNoEngine
	}
	if pause {
		return c.eng.Stop(hash)
	}
	return c.eng.Start(hash)
}

// Forget removes a film from todown's list. A film not finished yet is
// removed like Delete does (its torrent and own files go too): otherwise
// its torrent would download on, unseen.
func (c *Core) Forget(hash string) error {
	j := jobOf(strings.ToLower(hash))
	if j.Hash != "" && j.State != jobs.Done && j.State != jobs.Failed {
		if r := c.Delete(hash); len(r.Errors) > 0 {
			return errors.New(r.Errors[0])
		}
		return nil
	}
	dropSource(j)
	return forget(hash)
}

func forget(hash string) error {
	hash = strings.ToLower(hash)
	return jobs.Update(func(l []jobs.Job) ([]jobs.Job, error) {
		out := l[:0]
		for _, j := range l {
			if j.Hash != hash {
				out = append(out, j)
			}
		}
		return out, nil
	})
}

// Delete removes several downloads from todown at once. A download in
// progress is stopped and its own (partial or raw) files are erased; a
// finished film is only forgotten: its mkv is never touched. A film being
// converted is left alone and reported. Without the engine, the host
// completes the removal on its next pass.
func (c *Core) Delete(hashes ...string) DeleteResult {
	r := DeleteResult{Errors: []string{}}
	list, _ := jobs.List()
	byHash := map[string]jobs.Job{}
	for _, j := range list {
		byHash[strings.ToLower(j.Hash)] = j
	}
	for _, h := range hashes {
		h = strings.ToLower(h)
		j, isJob := byHash[h]
		name := h
		if isJob {
			name = j.Name()
			// Marked first, atomically: a host working on the film from an
			// older read of the queue then leaves it alone.
			_, ok, err := jobs.Claim(h, func(x jobs.Job) bool { return x.State != jobs.Running }, func(x *jobs.Job) {
				x.State = jobs.Removing
			})
			switch {
			case err != nil:
				r.Errors = append(r.Errors, name+": "+firstLine(err))
				continue
			case !ok && jobOf(h).Hash != "":
				r.Errors = append(r.Errors, name+": conversion en cours, réessaie dans un instant")
				continue
			case !ok:
				isJob = false // forgotten meanwhile
			}
		}
		if c.eng == nil {
			if !isJob {
				r.Errors = append(r.Errors, name+": "+ErrNoEngine.Error())
				continue
			}
			r.Deleted++ // the host completes it
			continue
		}
		keep := ""
		if isJob && j.State == jobs.Done {
			keep = j.Output
		}
		// Only the torrent's own files (raw or partial download) are erased,
		// never the finished mkv.
		if err := c.removeTorrent(h, keep); err != nil && !unreachable(err) {
			if isJob {
				setState(h, j.State) // not removed: back as it was
			}
			r.Errors = append(r.Errors, name+": "+firstLine(err))
			continue
		}
		if isJob {
			dropSource(j)
		}
		if err := forget(h); err != nil {
			r.Errors = append(r.Errors, name+": "+firstLine(err))
			continue
		}
		r.Deleted++
	}
	return r
}

// setState changes a job's state without touching its other fields.
func setState(hash string, st jobs.State) error {
	return jobs.Update(func(l []jobs.Job) ([]jobs.Job, error) {
		for i := range l {
			if l[i].Hash == hash {
				l[i].State, l[i].Updated = st, time.Now()
			}
		}
		return l, nil
	})
}

// Clean forgets the finished and failed films (their mkv stays).
func (c *Core) Clean() (int, error) {
	var gone []jobs.Job
	err := jobs.Update(func(l []jobs.Job) ([]jobs.Job, error) {
		out := l[:0]
		for _, j := range l {
			if j.State == jobs.Done || j.State == jobs.Failed {
				gone = append(gone, j)
				continue
			}
			out = append(out, j)
		}
		return out, nil
	})
	if err != nil {
		return 0, err
	}
	for _, j := range gone {
		dropSource(j)
	}
	return len(gone), nil
}
