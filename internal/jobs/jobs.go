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
	"syscall"
	"time"
)

type State string

const (
	Pending State = "en attente"
	Running State = "en traitement"
	Done    State = "terminé"
	Failed  State = "échec"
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
}

func (j Job) Name() string {
	if j.Year > 0 {
		return fmt.Sprintf("%s (%d)", j.Title, j.Year)
	}
	return j.Title
}

// Dir is where todown keeps its state and log (~/.local/state/todown).
func Dir() string {
	if d := os.Getenv("TODOWN_STATE_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "todown")
}

func LogPath() string { return filepath.Join(Dir(), "todown.log") }

func storePath() string { return filepath.Join(Dir(), "jobs.json") }

// Update loads the job list under an exclusive lock, lets fn modify it, and
// saves it back atomically.
func Update(fn func(jobs []Job) ([]Job, error)) error {
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(Dir(), "jobs.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)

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
	f, err := os.OpenFile(filepath.Join(Dir(), "watcher.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, err
	}
	f.Truncate(0)
	fmt.Fprintf(f, "%d\n", os.Getpid())
	return func() { syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, true, nil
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
