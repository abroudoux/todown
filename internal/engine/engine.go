// Package engine abstracts the torrent engine (Transmission today, an
// embedded engine later) so the rest of todown does not depend on either.
package engine

import "time"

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
	Close() error
}
