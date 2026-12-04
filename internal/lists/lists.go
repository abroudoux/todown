// Package lists remembers the imports of Letterboxd lists: the one running,
// the outcome of the last one, and the films that could not be downloaded.
package lists

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/gofrs/flock"

	"github.com/abroudoux/todown/internal/jobs"
)

// Missing is a film of an imported list that was not downloaded.
type Missing struct {
	Slug   string    `json:"slug"`
	Name   string    `json:"name"`
	List   string    `json:"list"` // list name
	URL    string    `json:"url"`  // list link, to import it again
	Reason string    `json:"reason"`
	When   time.Time `json:"when"`
	// Film is the film's Letterboxd link and Dir the list folder: a film
	// added from « Non téléchargés » goes there.
	Film string `json:"film,omitempty"`
	Dir  string `json:"dir,omitempty"`
	// Archive is the Internet Archive version found by its title only
	// (core.ArchivePrefix + item identifier), to be checked by the user.
	Archive string `json:"archive,omitempty"`
}

// Report is the outcome of an import.
type Report struct {
	List    string    `json:"list"`
	Dir     string    `json:"dir"`
	Started int       `json:"started"`
	Present int       `json:"present"`
	Missing int       `json:"missing"`
	Error   string    `json:"error,omitempty"`
	When    time.Time `json:"when"`
}

type Store struct {
	// Parents: where each list (by link) was last imported; its films go to
	// <parent>/<list name>.
	Parents map[string]string `json:"parents,omitempty"`
	// Skipped: the films (slugs) left out of each list (by link) when it was
	// last imported; importing it again leaves them out too.
	Skipped   map[string][]string `json:"skipped,omitempty"`
	Importing string              `json:"importing,omitempty"` // list being imported
	Last      *Report             `json:"last,omitempty"`
	Missing   []Missing           `json:"missing"`
}

func path() string { return filepath.Join(jobs.Dir(), "lists.json") }

// Update loads the store under an exclusive lock, lets fn modify it and saves it.
func Update(fn func(s *Store) error) error {
	unlock, err := lock("lists.lock", false)
	if err != nil {
		return err
	}
	defer unlock()
	s, err := load()
	if err != nil {
		return err
	}
	if err := fn(s); err != nil {
		return err
	}
	sort.SliceStable(s.Missing, func(i, j int) bool {
		if s.Missing[i].List != s.Missing[j].List {
			return s.Missing[i].List < s.Missing[j].List
		}
		return s.Missing[i].Name < s.Missing[j].Name
	})
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := path() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path())
}

// Load returns a snapshot of the store. Importing is cleared when no import
// holds the lock (e.g. one that crashed).
func Load() (*Store, error) {
	unlock, err := lock("lists.lock", false)
	if err != nil {
		return nil, err
	}
	s, err := load()
	unlock()
	if err != nil {
		return nil, err
	}
	if s.Importing != "" && !ImportRunning() {
		s.Importing = ""
	}
	return s, nil
}

func load() (*Store, error) {
	s := &Store{Missing: []Missing{}}
	data, err := os.ReadFile(path())
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, s); err != nil {
		return &Store{Missing: []Missing{}}, nil // older format (followed lists): start over
	}
	if s.Missing == nil {
		s.Missing = []Missing{}
	}
	return s, nil
}

// LockImport makes imports run one after the other: it waits for the
// running one.
func LockImport() (release func(), err error) { return lock("import.lock", false) }

// ImportRunning reports whether an import holds the lock.
func ImportRunning() bool {
	release, err := lock("import.lock", true)
	if err != nil {
		return errors.Is(err, errLocked)
	}
	release()
	return false
}

var errLocked = errors.New("verrou déjà pris")

func lock(name string, nonBlocking bool) (func(), error) {
	if err := os.MkdirAll(jobs.Dir(), 0o755); err != nil {
		return nil, err
	}
	l := flock.New(filepath.Join(jobs.Dir(), name))
	if nonBlocking {
		ok, err := l.TryLock()
		if err != nil {
			return nil, fmt.Errorf("verrou %s: %w", name, err)
		}
		if !ok {
			return nil, errLocked
		}
	} else if err := l.Lock(); err != nil {
		return nil, fmt.Errorf("verrou %s: %w", name, err)
	}
	return func() { l.Unlock() }, nil
}
