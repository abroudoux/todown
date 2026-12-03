package engine

import (
	"fmt"
	"strings"
	"time"

	"github.com/abroudoux/todown/internal/transmission"
)

type transmissionEngine struct{ c *transmission.Client }

// ErrUnreachable means the engine cannot be reached right now (the
// Transmission daemon is stopped); calls may succeed later.
var ErrUnreachable = transmission.ErrUnreachable

// WrapTransmission wraps a Transmission client without touching the
// daemon: for reading its state, or when it is not running yet (every call
// then fails with ErrUnreachable).
func WrapTransmission(client *transmission.Client) Engine {
	return &transmissionEngine{c: client}
}

// NewTransmission wraps a Transmission client. It disables the daemon's
// download queue so every movie downloads at once. An unreachable daemon is
// reported as transmission.ErrUnreachable.
func NewTransmission(client *transmission.Client) (Engine, error) {
	if err := client.DisableQueue(); err != nil {
		return nil, err
	}
	return &transmissionEngine{c: client}, nil
}

func (e *transmissionEngine) AddMetainfo(data []byte, dir string) (string, error) {
	res, err := e.c.AddMetainfo(data, dir)
	return strings.ToLower(res.Hash), err
}

func (e *transmissionEngine) AddMagnet(uri, dir string) (string, error) {
	res, err := e.c.AddMagnet(uri, dir)
	return strings.ToLower(res.Hash), err
}

func (e *transmissionEngine) Get(hash string) (Torrent, error) {
	s, err := e.c.Get(hash)
	if err != nil {
		return Torrent{}, err
	}
	return toTorrent(s), nil
}

func (e *transmissionEngine) List() ([]Torrent, error) {
	list, err := e.c.List()
	if err != nil {
		return nil, err
	}
	out := make([]Torrent, 0, len(list))
	for _, s := range list {
		out = append(out, toTorrent(s))
	}
	return out, nil
}

func (e *transmissionEngine) Start(hashes ...string) error { return e.c.StartMany(hashes) }
func (e *transmissionEngine) Stop(hashes ...string) error  { return e.c.StopMany(hashes) }

func (e *transmissionEngine) Remove(hash string, deleteData bool) error {
	return e.c.Remove(hash, deleteData)
}

// SetUploadLimit never seeds: the torrent stops once complete, and uploads
// are capped to kbps while downloading (0 = unlimited).
func (e *transmissionEngine) SetUploadLimit(hash string, kbps int) error {
	return e.c.SetSeeding(hash, false, kbps)
}

func (e *transmissionEngine) Close() error { return nil }

func toTorrent(s transmission.Status) Torrent {
	t := Torrent{
		Hash:     s.Hash,
		Name:     s.Name,
		Path:     s.Path(),
		Error:    s.ErrorString,
		Progress: s.PercentDone,
		Size:     s.Size,
		Left:     s.Left,
		Down:     s.RateDown,
		Up:       s.RateUp,
		ETA:      s.ETA,
		Peers:    s.PeersTotal,
		Seeders:  s.Peers,
		Added:    time.Unix(s.AddedDate, 0),
	}
	switch {
	case s.Error != 0:
		t.State = Error
	case s.Done():
		t.State = Done
	case s.State == 1 || s.State == 2:
		t.State = Checking
	case s.State == 3 || s.State == 5:
		t.State = Queued
	case s.State == 0:
		t.State = Paused
	default:
		t.State = Downloading
	}
	return t
}

func (e *transmissionEngine) Files(hash string) ([]File, error) {
	stats, err := e.c.Files(hash)
	if err != nil {
		return nil, err
	}
	if len(stats) == 0 {
		return nil, errNoFileList
	}
	out := make([]File, len(stats))
	for i, s := range stats {
		// Multi-file names start with the torrent's folder; a single file's
		// name is the torrent's name, with no folder.
		p := s.Name
		if _, rest, ok := strings.Cut(p, "/"); ok {
			p = rest
		}
		out[i] = File{Index: i, Path: p, Size: s.Length, Done: s.BytesCompleted}
	}
	return out, nil
}

func (e *transmissionEngine) SetWanted(hash string, wanted []int) error {
	stats, err := e.c.Files(hash)
	if err != nil {
		return err
	}
	if len(stats) == 0 {
		return errNoFileList
	}
	keep := make([]bool, len(stats))
	if wanted == nil {
		for i := range keep {
			keep[i] = true
		}
	}
	for _, i := range wanted {
		if i < 0 || i >= len(stats) {
			return fmt.Errorf("fichier %d absent du torrent", i)
		}
		keep[i] = true
	}
	var yes, no []int
	for i, k := range keep {
		if k {
			yes = append(yes, i)
		} else {
			no = append(no, i)
		}
	}
	return e.c.SetWanted(hash, yes, no)
}
