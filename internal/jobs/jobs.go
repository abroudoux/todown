// Package jobs persists the films waiting for post-processing, so the
// background watcher survives terminal closes and can wait for days.
package jobs

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"

	"github.com/abroudoux/todown/internal/paths"
)

type State string

const (
	Pending State = "en attente"
	Running State = "en traitement"
	Done    State = "terminé"
	Failed  State = "échec"
	// Removing: forgotten by the user; the host removes its torrent and
	// its own files, then drops the job.
	Removing State = "retrait"
)

type Job struct {
	Hash    string    `json:"hash"` // torrent info hash (lowercase)
	Title   string    `json:"title"`
	Year    int       `json:"year"`
	IMDbID  string    `json:"imdb_id"`
	OutDir  string    `json:"out_dir"`
	Seed    bool      `json:"seed,omitempty"` // keep sharing after the mkv is made
	State   State     `json:"state"`
	Error   string    `json:"error,omitempty"`
	Output  string    `json:"output,omitempty"`
	Added   time.Time `json:"added"`
	Updated time.Time `json:"updated"`
	RetryAt time.Time `json:"retry_at,omitempty"` // post-processing waits until then (subtitle quota)
	// Videos: paths inside the torrent of the videos to convert, one .mkv
	// each (episodes); empty for a single film.
	Videos []string `json:"videos,omitempty"`
	// Wanted: indexes of the torrent files to download, applied each time
	// the host adds the torrent to its engine; empty = all of them.
	Wanted []int `json:"wanted,omitempty"`

	// What the host needs to (re)add the torrent to its engine: a magnet
	// link or the path of a saved .torrent file, and the folder of the raw
	// files.
	Source      string `json:"source,omitempty"`
	DownloadDir string `json:"download_dir,omitempty"`
	Size        int64  `json:"size,omitempty"` // bytes of the release, for disk-space checks
	// InEngine: the host has added the torrent to its engine. A torrent
	// that vanishes afterwards was removed: it is not added again.
	InEngine bool `json:"in_engine,omitempty"`
}

func (j Job) Name() string {
	if j.Year > 0 {
		return fmt.Sprintf("%s (%d)", j.Title, j.Year)
	}
	return j.Title
}

// Dir is where todown keeps its state and log (see paths.StateDir).
func Dir() string { return paths.StateDir() }

func LogPath() string { return filepath.Join(Dir(), "todown.log") }

func storePath() string { return filepath.Join(Dir(), "jobs.json") }

// Update loads the job list under an exclusive lock, lets fn modify it, and
// saves it back atomically.
func Update(fn func(jobs []Job) ([]Job, error)) error {
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(Dir(), "jobs.lock"))
	if err := lock.Lock(); err != nil {
		return err
	}
	defer lock.Unlock()

	list, err := load()
	if err != nil {
		return err
	}
	list, err = fn(list)
	if err != nil {
		return err
	}
	return save(list)
}

// List returns a snapshot of the jobs.
func List() ([]Job, error) {
	var out []Job
	err := Update(func(l []Job) ([]Job, error) {
		out = append(out, l...)
		return l, nil
	})
	return out, err
}

// Add queues a job (replacing a previous job for the same torrent).
func Add(j Job) error {
	j.Hash = strings.ToLower(j.Hash)
	j.State = Pending
	j.Added = time.Now()
	j.Updated = j.Added
	return Update(func(l []Job) ([]Job, error) {
		out := l[:0]
		for _, x := range l {
			if x.Hash != j.Hash {
				out = append(out, x)
			}
		}
		return append(out, j), nil
	})
}

// Set changes the state of the job with the given hash.
func Set(hash string, state State, detail string) error {
	hash = strings.ToLower(hash)
	return Update(func(l []Job) ([]Job, error) {
		for i := range l {
			if l[i].Hash != hash {
				continue
			}
			l[i].State = state
			l[i].Updated = time.Now()
			l[i].RetryAt = time.Time{}
			switch state {
			case Failed:
				l[i].Error = detail
			case Done:
				l[i].Error, l[i].Output = "", detail
			default:
				l[i].Error = ""
			}
		}
		return l, nil
	})
}

func load() ([]Job, error) {
	data, err := os.ReadFile(storePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var l []Job
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, fmt.Errorf("%s illisible: %w", storePath(), err)
	}
	return l, nil
}

func save(l []Job) error {
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	tmp := storePath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, storePath())
}

// TryLockWatcher takes the single-instance lock of the background watcher.
// It returns ok=false if another watcher already holds it. The lock is held
// until release is called or the process exits.
func TryLockWatcher() (release func(), ok bool, err error) {
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		return nil, false, err
	}
	lock := flock.New(filepath.Join(Dir(), "watcher.lock"))
	locked, err := lock.TryLock()
	if err != nil {
		return nil, false, err
	}
	if !locked {
		return nil, false, nil
	}
	// The pid goes to its own file: on Windows the locked file cannot be
	// written through a second handle.
	pid := filepath.Join(Dir(), "watcher.pid")
	_ = os.WriteFile(pid, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o644)
	return func() {
		os.Remove(pid)
		lock.Unlock()
	}, true, nil
}

func pausedPath() string { return filepath.Join(Dir(), "paused") }

// Paused reports whether the user paused every download: list syncs then do
// not start new ones.
func Paused() bool {
	_, err := os.Stat(pausedPath())
	return err == nil
}

// SetPaused records the global pause.
func SetPaused(on bool) error {
	if !on {
		err := os.Remove(pausedPath())
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		return err
	}
	return os.WriteFile(pausedPath(), []byte(time.Now().Format(time.RFC3339)+"\n"), 0o644)
}

// Wait puts a downloaded film back in the queue until at, with the reason
// shown to the user.
func Wait(hash string, at time.Time, reason string) error {
	hash = strings.ToLower(hash)
	return Update(func(l []Job) ([]Job, error) {
		for i := range l {
			if l[i].Hash == hash {
				l[i].State, l[i].Error, l[i].RetryAt, l[i].Updated = Pending, reason, at, time.Now()
			}
		}
		return l, nil
	})
}

// Claim applies change to the job hash only if want accepts its current
// state, atomically (compare-and-set). It returns the job after the change
// and whether it was applied.
func Claim(hash string, want func(Job) bool, change func(*Job)) (Job, bool, error) {
	hash = strings.ToLower(hash)
	var out Job
	ok := false
	err := Update(func(l []Job) ([]Job, error) {
		for i := range l {
			if l[i].Hash == hash && want(l[i]) {
				change(&l[i])
				l[i].Updated = time.Now()
				out, ok = l[i], true
			}
		}
		return l, nil
	})
	return out, ok && err == nil, err
}
