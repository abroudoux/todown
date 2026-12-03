// Package enginetest is an in-memory engine.Engine for the tests of the
// packages built on the engine (server, client): no network, no files.
package enginetest

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/abroudoux/todown/internal/engine"
	"github.com/abroudoux/todown/internal/torrentfile"
)

// Engine is an in-memory engine.Engine. Torrents added by magnet are
// "downloading" until Put changes them.
type Engine struct {
	mu       sync.Mutex
	torrents map[string]engine.Torrent
	files    map[string][]engine.File
	wanted   map[string][]int
}

func New() *Engine {
	return &Engine{torrents: map[string]engine.Torrent{}, files: map[string][]engine.File{}, wanted: map[string][]int{}}
}

// PutFiles sets the files Files returns for a torrent.
func (e *Engine) PutFiles(hash string, files []engine.File) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.files[strings.ToLower(hash)] = files
}

// Wanted returns the last selection given to SetWanted (nil = every file)
// and whether SetWanted was called.
func (e *Engine) Wanted(hash string) ([]int, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	w, ok := e.wanted[strings.ToLower(hash)]
	return w, ok
}

// Put sets (or replaces) a torrent.
func (e *Engine) Put(t engine.Torrent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.torrents[strings.ToLower(t.Hash)] = t
}

// AddMetainfo adds a .torrent: "downloading" with its files (none done)
// until Put or PutFiles change them.
func (e *Engine) AddMetainfo(data []byte, dir string) (string, error) {
	info, err := torrentfile.Parse(data)
	if err != nil {
		return "", err
	}
	h := strings.ToLower(info.Hash)
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.torrents[h]; !ok {
		e.torrents[h] = engine.Torrent{Hash: h, Name: info.Name, Path: dir + "/" + info.Name, State: engine.Downloading, Added: time.Now()}
		var files []engine.File
		for _, f := range info.Files {
			files = append(files, engine.File{Index: f.Index, Path: f.Path, Size: f.Size})
		}
		e.files[h] = files
	}
	return h, nil
}

func (e *Engine) AddMagnet(uri, dir string) (string, error) {
	h := strings.TrimPrefix(strings.SplitN(uri, "&", 2)[0], "magnet:?xt=urn:btih:")
	h = strings.ToLower(h)
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.torrents[h]; !ok {
		e.torrents[h] = engine.Torrent{Hash: h, Name: h, Path: dir + "/" + h, State: engine.Downloading, Added: time.Now()}
	}
	return h, nil
}

func (e *Engine) Get(hash string) (engine.Torrent, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	t, ok := e.torrents[strings.ToLower(hash)]
	if !ok {
		return engine.Torrent{}, fmt.Errorf("torrent introuvable : %s", hash)
	}
	return t, nil
}

func (e *Engine) List() ([]engine.Torrent, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]engine.Torrent, 0, len(e.torrents))
	for _, t := range e.torrents {
		out = append(out, t)
	}
	return out, nil
}

func (e *Engine) set(state engine.State, hashes []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, h := range hashes {
		if t, ok := e.torrents[strings.ToLower(h)]; ok && t.State != engine.Done {
			t.State = state
			e.torrents[strings.ToLower(h)] = t
		}
	}
}

func (e *Engine) Start(hashes ...string) error { e.set(engine.Downloading, hashes); return nil }
func (e *Engine) Stop(hashes ...string) error  { e.set(engine.Paused, hashes); return nil }

func (e *Engine) Remove(hash string, deleteData bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.torrents[strings.ToLower(hash)]; !ok {
		return fmt.Errorf("torrent introuvable : %s", hash)
	}
	delete(e.torrents, strings.ToLower(hash))
	return nil
}

func (e *Engine) SetUploadLimit(hash string, kbps int) error { return nil }
func (e *Engine) Close() error                               { return nil }

func (e *Engine) Files(hash string) ([]engine.File, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	files, ok := e.files[strings.ToLower(hash)]
	if !ok {
		return nil, fmt.Errorf("enginetest: pas de fichiers pour %s", hash)
	}
	return append([]engine.File(nil), files...), nil
}

func (e *Engine) SetWanted(hash string, wanted []int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.torrents[strings.ToLower(hash)]; !ok {
		return fmt.Errorf("torrent introuvable : %s", hash)
	}
	if wanted != nil {
		wanted = append([]int{}, wanted...)
	}
	e.wanted[strings.ToLower(hash)] = wanted
	return nil
}
