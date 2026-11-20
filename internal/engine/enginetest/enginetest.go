// Package enginetest is an in-memory engine.Engine for the tests of the
// packages built on the engine (server, client): no network, no files.
package enginetest

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/abroudoux/todown/internal/engine"
)

// Engine is an in-memory engine.Engine. Torrents added by magnet are
// "downloading" until Put changes them.
type Engine struct {
	mu       sync.Mutex
	torrents map[string]engine.Torrent
}

func New() *Engine { return &Engine{torrents: map[string]engine.Torrent{}} }

// Put sets (or replaces) a torrent.
func (e *Engine) Put(t engine.Torrent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.torrents[strings.ToLower(t.Hash)] = t
}

func (e *Engine) AddMetainfo(data []byte, dir string) (string, error) {
	return "", fmt.Errorf("enginetest: .torrent non pris en charge")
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
