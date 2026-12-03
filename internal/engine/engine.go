// Package engine abstracts the torrent engine (Transmission today, an
// embedded engine later) so the rest of todown does not depend on either.
package engine

import (
	"errors"
	"time"
)

// State is the simplified lifecycle state of a torrent.
type State int

const (
	Downloading State = iota
	Paused
	Checking
	Queued
	Done
	Error
)

// Torrent is the engine-independent view of a torrent.
type Torrent struct {
	Hash, Name, Path, Error string
	Progress                float64
	Size, Left, Down, Up    int64
	ETA                     int64
	Peers, Seeders          int
	State                   State
	Added                   time.Time
}

// File is one file of a torrent. Path is relative to the torrent's root,
// with "/" separators: relative to Torrent.Path in a multi-file torrent, and
// the file name itself (Torrent.Name) in a single-file one. Index is its
// position in the metainfo (padding files included). Done counts the bytes
// already downloaded.
type File struct {
	Index      int
	Path       string
	Size, Done int64
}

// errNoFileList: a magnet whose metadata has not arrived yet.
var errNoFileList = errors.New("la liste des fichiers du torrent n'est pas encore connue")

// Engine is what todown needs from a torrent engine.
type Engine interface {
	AddMetainfo(data []byte, dir string) (hash string, err error)
	AddMagnet(uri, dir string) (hash string, err error)
	Get(hash string) (Torrent, error)
	List() ([]Torrent, error)
	Start(hashes ...string) error
	Stop(hashes ...string) error
	Remove(hash string, deleteData bool) error
	SetUploadLimit(hash string, kbps int) error // 0 = unlimited
	// Files lists the torrent's files in metainfo order; it fails while a
	// magnet's metadata is still unknown.
	Files(hash string) ([]File, error)
	// SetWanted downloads only the files at these indexes (metainfo order);
	// the others are not downloaded. nil means every file. A finished torrent
	// given files it lacks downloads again.
	SetWanted(hash string, wanted []int) error
	Close() error
}
