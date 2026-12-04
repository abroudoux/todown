package core

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/engine"
	"github.com/zalando/go-keyring"
)

// isolate points every todown folder to temp folders and silences
// notifications, so tests never touch the real state, keychain or films.
func isolate(t *testing.T) (films string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("TODOWN_STATE_DIR", t.TempDir())
	t.Setenv("TODOWN_DOWNLOAD_DIR", "")
	t.Setenv("TODOWN_NO_NOTIFY", "1")
	for _, k := range []string{"OPENSUBTITLES_API_KEY", "OPENSUBTITLES_USERNAME", "OPENSUBTITLES_PASSWORD"} {
		t.Setenv(k, "")
	}
	keyring.MockInit()
	return filepath.Join(home, "films")
}

// fakeAwake records the keep-awake requests.
type fakeAwake struct {
	mu  sync.Mutex
	log []bool
}

func (f *fakeAwake) set(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, on)
}

func (f *fakeAwake) last() (bool, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.log) == 0 {
		return false, false
	}
	return f.log[len(f.log)-1], true
}

type notification struct{ title, msg string }

// newTest builds a Core over eng with fakes for the OS-facing parts.
func newTest(t *testing.T, eng engine.Engine) (*Core, *fakeAwake, *[]notification) {
	t.Helper()
	c := New(config.Config{FilmsDir: filepath.Join(t.TempDir(), "films")}, eng)
	aw := &fakeAwake{}
	c.awake = aw
	var notes []notification
	var mu sync.Mutex
	c.Notify = func(title, msg string) {
		mu.Lock()
		notes = append(notes, notification{title, msg})
		mu.Unlock()
	}
	c.PollEvery = 10 * time.Millisecond
	c.minFree = 0
	return c, aw, &notes
}

type addCall struct{ kind, src, dir string }
type removeCall struct {
	hash string
	data bool
}

// fakeEngine is an in-memory engine.Engine.
type fakeEngine struct {
	mu          sync.Mutex
	torrents    map[string]*engine.Torrent
	added       []addCall
	removed     []removeCall
	limits      map[string]int
	stopped     []string
	started     []string
	unreachable bool
	files       map[string][]engine.File // returned by Files
	wanted      map[string][]int         // last SetWanted per hash (nil = all)
	wantedErr   error                    // returned by SetWanted
}

func newFakeEngine() *fakeEngine {
	return &fakeEngine{torrents: map[string]*engine.Torrent{}, limits: map[string]int{}}
}

func (f *fakeEngine) put(t engine.Torrent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.torrents[t.Hash] = &t
}

func (f *fakeEngine) err() error {
	if f.unreachable {
		return fmt.Errorf("%w (fake)", engine.ErrUnreachable)
	}
	return nil
}

func (f *fakeEngine) add(kind, src, hash, dir string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err(); err != nil {
		return "", err
	}
	f.added = append(f.added, addCall{kind, src, dir})
	if _, ok := f.torrents[hash]; !ok {
		f.torrents[hash] = &engine.Torrent{Hash: hash, Name: hash, Path: filepath.Join(dir, hash), State: engine.Downloading, Added: time.Now()}
	}
	return hash, nil
}

func (f *fakeEngine) AddMetainfo(data []byte, dir string) (string, error) {
	h, _ := infoHash(data)
	return f.add("metainfo", string(data), h, dir)
}

func (f *fakeEngine) AddMagnet(uri, dir string) (string, error) {
	h := strings.ToLower(strings.TrimPrefix(strings.SplitN(uri, "&", 2)[0], "magnet:?xt=urn:btih:"))
	return f.add("magnet", uri, h, dir)
}

func (f *fakeEngine) Get(hash string) (engine.Torrent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err(); err != nil {
		return engine.Torrent{}, err
	}
	t, ok := f.torrents[hash]
	if !ok {
		return engine.Torrent{}, fmt.Errorf("torrent introuvable : %s", hash)
	}
	return *t, nil
}

func (f *fakeEngine) List() ([]engine.Torrent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err(); err != nil {
		return nil, err
	}
	var out []engine.Torrent
	for _, t := range f.torrents {
		out = append(out, *t)
	}
	return out, nil
}

func (f *fakeEngine) Start(hashes ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, h := range hashes {
		f.started = append(f.started, h)
		if t, ok := f.torrents[h]; ok && t.State == engine.Paused {
			t.State = engine.Downloading
		}
	}
	return f.err()
}

func (f *fakeEngine) Stop(hashes ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, h := range hashes {
		f.stopped = append(f.stopped, h)
		if t, ok := f.torrents[h]; ok && t.State != engine.Done {
			t.State = engine.Paused
		}
	}
	return f.err()
}

func (f *fakeEngine) Remove(hash string, deleteData bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err(); err != nil {
		return err
	}
	if _, ok := f.torrents[hash]; !ok {
		return fmt.Errorf("torrent introuvable : %s", hash)
	}
	delete(f.torrents, hash)
	f.removed = append(f.removed, removeCall{hash, deleteData})
	return nil
}

func (f *fakeEngine) SetUploadLimit(hash string, kbps int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.limits[hash] = kbps
	return f.err()
}

func (f *fakeEngine) Close() error { return nil }

func (f *fakeEngine) Files(hash string) ([]engine.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err(); err != nil {
		return nil, err
	}
	files, ok := f.files[hash]
	if !ok {
		return nil, fmt.Errorf("pas de fichiers pour %s", hash)
	}
	return append([]engine.File(nil), files...), nil
}

func (f *fakeEngine) SetWanted(hash string, wanted []int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err(); err != nil {
		return err
	}
	if f.wantedErr != nil {
		return f.wantedErr
	}
	if f.wanted == nil {
		f.wanted = map[string][]int{}
	}
	if wanted != nil {
		wanted = append([]int{}, wanted...)
	}
	f.wanted[hash] = wanted
	return nil
}

// roundTrip routes every HTTP request of a test to handler, whatever the host.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func reply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Status: fmt.Sprintf("%d", status),
		Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
}
