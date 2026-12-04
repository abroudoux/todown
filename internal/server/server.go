// Package server is todown's host process API. The embedded torrent engine
// lives in one process: that process (todown __serve) hosts core.Core and
// the engine, and the CLI and the desktop app are its clients over a local
// HTTP JSON API (see package client).
//
// Security: the API listens on 127.0.0.1 only, on a random port. Every
// request carries "Authorization: Bearer <token>", the token being 32 random
// bytes written with the port in serve.json (mode 0600, readable by the user
// only). Requests whose Host is not 127.0.0.1:<port> or localhost:<port> are
// refused (DNS rebinding), and no CORS header is ever sent.
//
// Routes (JSON in, JSON out, the same JSON as `todown json …`):
//
//	GET  /ping                      {"ok":true, "version": …}: keeps the host alive
//	POST /shutdown                  {"ok":true}: stops the host gracefully (a
//	                                client of another version replaces it)
//	GET  /status                    core.APIStatus
//	POST /resolve      {link}       core.APIResolved
//	POST /add          {link, hash, out_dir?, upload_kbps?}  core.APIJob
//	POST /remove       {hash}       {"ok":true}
//	POST /pause        {hash}       {"ok":true}
//	POST /resume       {hash}       {"ok":true}
//	POST /pause-all                 {"ok":true}
//	POST /resume-all                {"ok":true}
//	POST /delete       {hash}       {"ok":true}
//	POST /delete-many  {hashes}     core.DeleteResult
//	POST /list-import  {link, parent?, wait?}  {"ok":true}, or lists.Report with wait
//	GET  /films-dir                 {"films_dir": …}
//	POST /films-dir    {dir}        {"films_dir": …}
//	GET  /missing                   core.APIMissingReport
//	POST /missing-clear             {"ok":true}
//	POST /missing-remove {ids}      {"ok":true}
//	POST /missing-add  {id, hash}   core.APIJob: downloads a film not downloaded
//	                                into its list folder, and forgets it
//	POST /clean                     {"removed": n}
//	POST /retry                     {"retried": n}
//	GET  /setup/state               setup.SetupState
//	POST /setup/install {force?}    newline-delimited JSON, see handleInstall
//	                                (force: reinstall every published tool)
//	POST /setup/films-dir {dir}     {"films_dir": …}
//	POST /setup/opensubtitles {user, pass}  {"ok":true}
//	POST /setup/opensubtitles/skip  {"ok":true}
//	POST /setup/opensubtitles/apikey/clear  {"ok":true}
//	POST /setup/opensubtitles/clear {"ok":true}: forgets the stored account
//	POST /setup/engine {engine}     {"ok":true}: used from the host's next start
//	POST /setup/finish              {"ok":true}
//	POST /torrent/open {path}       core.APITorrentPreview: starts the analysis of a .torrent
//	GET  /torrent/preview?hash=     core.APITorrentPreview (the app polls it)
//	POST /torrent/start {hash, out_dir?, letterboxd?}  core.APIJob
//	POST /torrent/cancel {hash}     {"ok":true}
//
// A failure answers {"error": "…"} with a 4xx or 5xx status.
package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofrs/flock"

	"github.com/abroudoux/todown/internal/core"
	"github.com/abroudoux/todown/internal/letterboxd"
	"github.com/abroudoux/todown/internal/lists"
	"github.com/abroudoux/todown/internal/paths"
	"github.com/abroudoux/todown/internal/setup"
	"github.com/abroudoux/todown/internal/version"
)

const (
	// DefaultIdleAfter: the host stops when nothing is in progress and no
	// client called it for that long. The app pings every 30 s.
	DefaultIdleAfter  = 5 * time.Minute
	defaultCheckEvery = 15 * time.Second
	maxBody           = 1 << 20
)

// ErrRunning means another host already serves this state folder.
var ErrRunning = errors.New("un hôte todown tourne déjà")

// Info is the content of serve.json: how clients reach the host.
type Info struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

// InfoPath is serve.json, in the state folder.
func InfoPath() string { return filepath.Join(paths.StateDir(), "serve.json") }

// ReadInfo reads serve.json. It may be stale (host stopped abruptly):
// clients check that the host answers.
func ReadInfo() (Info, error) {
	data, err := os.ReadFile(InfoPath())
	if err != nil {
		return Info{}, err
	}
	var i Info
	if err := json.Unmarshal(data, &i); err != nil {
		return Info{}, fmt.Errorf("%s illisible: %w", InfoPath(), err)
	}
	return i, nil
}

// Server is the host API around a Core that owns the engine.
type Server struct {
	Core *core.Core
	// IdleAfter: stop when nothing is in progress and no request came for
	// that long (DefaultIdleAfter when zero).
	IdleAfter time.Duration
	// CheckEvery is how often the idle condition is checked.
	CheckEvery time.Duration
	// Agent reports whether the automatic relaunch (launchd) is installed,
	// shown by /status. Nil: false.
	Agent func() bool
	// Logf receives the host's log lines.
	Logf func(format string, args ...any)

	// Test seams.
	install         func(ctx context.Context, progress func(tool string, done, total int64)) error
	reinstall       func(ctx context.Context, progress func(tool string, done, total int64)) error
	importList      func(ctx context.Context, link, parent string, skip []string) (lists.Report, error)
	busy            func() bool
	shutdownTimeout time.Duration // requests still answered after that are cancelled
	drainTimeout    time.Duration // then wait that long for them and the imports

	stopReq  chan struct{} // closed by POST /shutdown
	stopOnce sync.Once
	work     sync.WaitGroup // requests being answered and list imports
	token    string
	port     int
	lastSeen atomic.Int64 // unix nanoseconds of the last request
	inFlight atomic.Int32 // requests being answered
	imports  atomic.Int32 // list imports running
}

// Serve hosts c until ctx is done or the host is idle (see Server).
func Serve(ctx context.Context, c *core.Core) error { return (&Server{Core: c}).Serve(ctx) }

// Serve runs the host: the API and c.Run. The caller already holds the
// single-instance lock of the host (jobs.TryLockWatcher), taken before
// opening the engine; Serve also takes its own lock (serve.lock), so a
// second Serve on the same state folder fails with ErrRunning.
func (s *Server) Serve(ctx context.Context) error {
	c := s.Core
	if c == nil || c.Engine() == nil {
		return core.ErrNoEngine
	}
	if s.IdleAfter <= 0 {
		s.IdleAfter = DefaultIdleAfter
	}
	if s.CheckEvery <= 0 {
		s.CheckEvery = defaultCheckEvery
	}
	if s.Logf == nil {
		s.Logf = func(string, ...any) {}
	}
	if s.install == nil {
		s.install = setup.InstallMissing
	}
	if s.reinstall == nil {
		s.reinstall = setup.ReinstallTools
	}
	if s.importList == nil {
		s.importList = c.ImportList
	}
	if s.busy == nil {
		s.busy = c.Busy
	}
	if s.shutdownTimeout <= 0 {
		s.shutdownTimeout = 5 * time.Second
	}
	if s.drainTimeout <= 0 {
		s.drainTimeout = 15 * time.Second
	}

	if err := os.MkdirAll(paths.StateDir(), 0o755); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(paths.StateDir(), "serve.lock"))
	locked, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !locked {
		return ErrRunning
	}
	defer lock.Unlock()

	// One host at a time: a film left "en traitement" was interrupted.
	if n, err := c.RecoverInterrupted(); err != nil {
		return err
	} else if n > 0 {
		s.Logf("%d film(s) interrompu(s) remis en attente", n)
	}
	// .torrent analyses of the previous host: no window waits for them.
	if n := c.DropStaleAnalyses(); n > 0 {
		s.Logf("%d analyse(s) de .torrent abandonnée(s) retirée(s)", n)
	}

	tok := make([]byte, 32)
	if _, err := rand.Read(tok); err != nil {
		return err
	}
	s.token = hex.EncodeToString(tok)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	s.port = ln.Addr().(*net.TCPAddr).Port
	s.lastSeen.Store(time.Now().UnixNano())
	s.stopReq = make(chan struct{})

	// Requests and the imports they start run under workCtx: cancelled when
	// the host stops, so none still uses the engine once Serve returns.
	workCtx, stopWork := context.WithCancel(context.Background())
	defer stopWork()
	hs := &http.Server{Handler: s.handler(workCtx), ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return workCtx }}
	srvErr := make(chan error, 1)
	go func() { srvErr <- hs.Serve(ln) }()
	if err := writeInfo(Info{Port: s.port, Token: s.token, PID: os.Getpid()}); err != nil {
		hs.Close()
		return err
	}
	info := Info{Port: s.port, Token: s.token, PID: os.Getpid()}
	defer removeInfo(s.token)
	s.Logf("hôte prêt sur 127.0.0.1:%d (pid %d)", s.port, os.Getpid())

	runCtx, stopRun := context.WithCancel(context.Background())
	defer stopRun()
	c.ExitWhenIdle = false
	runErr := make(chan error, 1)
	go func() { runErr <- c.Run(runCtx) }()

	tick := time.NewTicker(s.CheckEvery)
	defer tick.Stop()
	var result error
loop:
	for {
		select {
		case <-ctx.Done():
			s.Logf("hôte arrêté")
			break loop
		case <-s.stopReq:
			s.Logf("arrêt demandé par un client, hôte arrêté")
			break loop
		case err := <-srvErr:
			result = err
			break loop
		case err := <-runErr:
			runErr <- err // read again below
			result = err
			break loop
		case <-tick.C:
			if s.idle() {
				s.Logf("plus rien en cours ni aucun client depuis %s, arrêt", s.IdleAfter)
				break loop
			}
			// serve.json removed by someone: without it no client finds us.
			if i, err := ReadInfo(); err != nil || i != info {
				if err := writeInfo(info); err == nil {
					s.Logf("serve.json réécrit")
				}
			}
		}
	}
	// Stop answering first (requests in flight get shutdownTimeout to end),
	// then cancel what still runs: requests, list imports and the host loop
	// (an mkv being made is put back in the queue by Run). Serve returns
	// once they are over, so the caller may close the engine.
	shutCtx, cancel := context.WithTimeout(context.Background(), s.shutdownTimeout)
	defer cancel()
	hs.Shutdown(shutCtx)
	stopWork()
	stopRun()
	drained := make(chan struct{})
	go func() { s.work.Wait(); close(drained) }()
	select {
	case <-drained:
	case <-time.After(s.drainTimeout):
		s.Logf("des requêtes ou imports ne se sont pas arrêtés en %s, arrêt quand même", s.drainTimeout)
	}
	if err := <-runErr; result == nil {
		result = err
	}
	return result
}

// idle: no request in flight or for IdleAfter, no import running and no
// film needing the host.
func (s *Server) idle() bool {
	if s.inFlight.Load() > 0 || s.imports.Load() > 0 {
		return false
	}
	if time.Since(time.Unix(0, s.lastSeen.Load())) < s.IdleAfter {
		return false
	}
	return !s.busy()
}

func writeInfo(i Info) error {
	data, err := json.Marshal(i)
	if err != nil {
		return err
	}
	tmp := InfoPath() + ".tmp"
	os.Remove(tmp)
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, InfoPath())
}

// removeInfo removes serve.json if it is still this host's.
func removeInfo(token string) {
	if i, err := ReadInfo(); err == nil && i.Token == token {
		os.Remove(InfoPath())
	}
}

// handler checks the Host and the token of every request, then routes it.
func (s *Server) handler(workCtx context.Context) http.Handler {
	mux := http.NewServeMux()
	s.routes(mux, workCtx)
	want := []byte("Bearer " + s.token)
	port := strconv.Itoa(s.port)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "127.0.0.1:"+port && r.Host != "localhost:"+port {
			fail(w, http.StatusForbidden, errors.New("hôte refusé"))
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			fail(w, http.StatusUnauthorized, errors.New("jeton absent ou invalide"))
			return
		}
		s.work.Add(1)
		defer s.work.Done()
		s.inFlight.Add(1)
		s.lastSeen.Store(time.Now().UnixNano())
		defer func() {
			s.lastSeen.Store(time.Now().UnixNano())
			s.inFlight.Add(-1)
		}()
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		mux.ServeHTTP(w, r)
	})
}

// Request bodies.
type (
	linkReq struct {
		Link string `json:"link"`
	}
	addReq struct {
		Link       string `json:"link"`
		Hash       string `json:"hash"`
		OutDir     string `json:"out_dir,omitempty"`
		UploadKBps *int   `json:"upload_kbps,omitempty"`
	}
	hashReq struct {
		Hash string `json:"hash"`
	}
	hashesReq struct {
		Hashes []string `json:"hashes"`
	}
	importReq struct {
		Link   string   `json:"link"`
		Parent string   `json:"parent,omitempty"`
		Skip   []string `json:"skip"`           // films (slugs) to leave out; null: as last time
		Wait   bool     `json:"wait,omitempty"` // answer with the report once done
	}
	dirReq struct {
		Dir string `json:"dir"`
	}
	idsReq struct {
		IDs []string `json:"ids"`
	}
	missingAddReq struct {
		ID   string `json:"id"`
		Hash string `json:"hash"`
	}
	engineReq struct {
		Engine string `json:"engine"`
	}
	openReq struct {
		Path string `json:"path"`
	}
	torrentStartReq struct {
		Hash       string `json:"hash"`
		OutDir     string `json:"out_dir,omitempty"`
		Letterboxd string `json:"letterboxd,omitempty"`
	}
	loginReq struct {
		APIKey string `json:"api_key"`
		User   string `json:"user"`
		Pass   string `json:"pass"`
	}
)

var okResp = map[string]bool{"ok": true}

func (s *Server) routes(mux *http.ServeMux, workCtx context.Context) {
	c := s.Core
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fail(w, http.StatusNotFound, fmt.Errorf("commande inconnue: %s", strings.TrimPrefix(r.URL.Path, "/")))
	})
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{"ok": true, "version": version.Version})
	})
	// The same graceful stop as SIGTERM: the engine keeps its state, so the
	// downloads go on in the next host.
	mux.HandleFunc("POST /shutdown", func(w http.ResponseWriter, r *http.Request) {
		reply(w, okResp)
		s.stopOnce.Do(func() { close(s.stopReq) })
	})
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		st, err := c.Status()
		if err == nil {
			st.Busy = s.imports.Load() > 0 || s.busy()
		}
		if err == nil && s.Agent != nil {
			st.Agent = s.Agent()
			st.SubtitlesReady = st.SubtitlesReady || st.Agent
		}
		answer(w, st, err)
	})
	handle(mux, "POST /resolve", func(in linkReq) (any, error) { return c.Resolve(in.Link) })
	handle(mux, "POST /add", func(in addReq) (any, error) {
		j, err := c.AddTo(in.Link, in.Hash, in.OutDir)
		if err == nil && in.UploadKBps != nil && *in.UploadKBps != c.UploadKBps {
			_ = c.Engine().SetUploadLimit(j.Hash, *in.UploadKBps) // non-fatal, like afterAdd
		}
		return j, err
	})
	handle(mux, "POST /remove", func(in hashReq) (any, error) { return okResp, c.Forget(in.Hash) })
	handle(mux, "POST /pause", func(in hashReq) (any, error) { return okResp, c.Pause(in.Hash, true) })
	handle(mux, "POST /resume", func(in hashReq) (any, error) { return okResp, c.Pause(in.Hash, false) })
	handle(mux, "POST /pause-all", func(struct{}) (any, error) { return okResp, c.PauseAll(true) })
	handle(mux, "POST /resume-all", func(struct{}) (any, error) { return okResp, c.PauseAll(false) })
	handle(mux, "POST /delete", func(in hashReq) (any, error) {
		// A film already gone (forgotten meanwhile) counts as deleted.
		if r := c.Delete(in.Hash); len(r.Errors) > 0 {
			return nil, errors.New(r.Errors[0])
		}
		return okResp, nil
	})
	handle(mux, "POST /delete-many", func(in hashesReq) (any, error) { return c.Delete(in.Hashes...), nil })
	mux.HandleFunc("POST /list-import", func(w http.ResponseWriter, r *http.Request) {
		var in importReq
		if !decode(w, r, &in) {
			return
		}
		if _, err := letterboxd.NormalizeListURL(in.Link); err != nil {
			answer(w, nil, err)
			return
		}
		s.imports.Add(1)
		if in.Wait {
			defer s.imports.Add(-1)
			rep, err := s.importList(r.Context(), in.Link, in.Parent, in.Skip)
			answer(w, rep, err)
			return
		}
		s.work.Add(1) // the request holds work: not zero here
		go func() {
			defer s.work.Done()
			defer s.imports.Add(-1)
			if _, err := s.importList(workCtx, in.Link, in.Parent, in.Skip); err != nil {
				s.Logf("import de %s: %v", in.Link, err)
			}
		}()
		reply(w, okResp)
	})
	filmsDir := func(in dirReq) (any, error) {
		if in.Dir != "" {
			if err := c.SetFilmsDir(in.Dir); err != nil {
				return nil, err
			}
		}
		return map[string]string{"films_dir": c.FilmsDir()}, nil
	}
	handle(mux, "GET /films-dir", filmsDir)
	handle(mux, "POST /films-dir", filmsDir)
	handle(mux, "GET /missing", func(struct{}) (any, error) { return c.Missing() })
	handle(mux, "POST /missing-clear", func(struct{}) (any, error) { return okResp, c.ClearMissing() })
	handle(mux, "POST /missing-remove", func(in idsReq) (any, error) { return okResp, c.RemoveMissing(in.IDs...) })
	handle(mux, "POST /missing-add", func(in missingAddReq) (any, error) { return c.AddMissing(in.ID, in.Hash) })
	handle(mux, "POST /clean", func(struct{}) (any, error) {
		n, err := c.Clean()
		return map[string]int{"removed": n}, err
	})
	handle(mux, "POST /retry", func(struct{}) (any, error) {
		n, err := c.Retry()
		return map[string]int{"retried": n}, err
	})

	handle(mux, "POST /torrent/open", func(in openReq) (any, error) { return c.OpenTorrent(workCtx, in.Path) })
	mux.HandleFunc("GET /torrent/preview", func(w http.ResponseWriter, r *http.Request) {
		p, err := c.TorrentPreview(r.URL.Query().Get("hash"))
		answer(w, p, err)
	})
	handle(mux, "POST /torrent/start", func(in torrentStartReq) (any, error) {
		return c.StartTorrent(in.Hash, in.OutDir, in.Letterboxd)
	})
	handle(mux, "POST /torrent/cancel", func(in hashReq) (any, error) { return okResp, c.CancelTorrent(in.Hash) })

	handle(mux, "GET /setup/state", func(struct{}) (any, error) { return setup.State(), nil })
	mux.HandleFunc("POST /setup/install", s.handleInstall)
	// Through the Core, so the host's films folder changes too.
	handle(mux, "POST /setup/films-dir", filmsDir)
	handle(mux, "POST /setup/opensubtitles", func(in loginReq) (any, error) {
		return okResp, setup.SetOpenSubtitles(in.APIKey, in.User, in.Pass)
	})
	handle(mux, "POST /setup/opensubtitles/skip", func(struct{}) (any, error) { return okResp, setup.SkipOpenSubtitles() })
	handle(mux, "POST /setup/opensubtitles/clear", func(struct{}) (any, error) { return okResp, setup.ClearOpenSubtitles() })
	handle(mux, "POST /setup/opensubtitles/apikey/clear", func(struct{}) (any, error) { return okResp, setup.ClearAPIKey() })
	handle(mux, "POST /setup/engine", func(in engineReq) (any, error) { return okResp, setup.SetEngine(in.Engine) })
	handle(mux, "POST /setup/finish", func(struct{}) (any, error) { return okResp, setup.Finish() })
}

// Progress is one line of the /setup/install stream. The stream is
// newline-delimited JSON: progress lines {"tool","done","total"}, then one
// last line {"ok":true} or {"error":"…"}. The status is 200 once the
// stream has started: the outcome is that last line.
type Progress struct {
	Tool  string `json:"tool,omitempty"`
	Done  int64  `json:"done,omitempty"`
	Total int64  `json:"total,omitempty"`
	OK    bool   `json:"ok,omitempty"`
	Error string `json:"error,omitempty"`
}

func (s *Server) handleInstall(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	var mu sync.Mutex
	enc := json.NewEncoder(w)
	send := func(p Progress) {
		mu.Lock()
		defer mu.Unlock()
		enc.Encode(p)
		if flusher != nil {
			flusher.Flush()
		}
	}
	// At most one line per tool every 100 ms, plus its last one.
	last := map[string]time.Time{}
	var in struct {
		Force bool `json:"force"` // reinstall every published tool
	}
	if r.ContentLength != 0 {
		json.NewDecoder(r.Body).Decode(&in) // no body: install the missing ones
	}
	run := s.install
	if in.Force {
		run = s.reinstall
	}
	err := run(r.Context(), func(tool string, done, total int64) {
		if done < total && time.Since(last[tool]) < 100*time.Millisecond {
			return
		}
		last[tool] = time.Now()
		send(Progress{Tool: tool, Done: done, Total: total})
	})
	if err != nil {
		send(Progress{Error: firstLine(err)})
		return
	}
	send(Progress{OK: true})
}

// handle registers a JSON route: the body (optional) is decoded into In.
func handle[In any](mux *http.ServeMux, pattern string, fn func(In) (any, error)) {
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		var in In
		if !decode(w, r, &in) {
			return
		}
		out, err := fn(in)
		answer(w, out, err)
	})
}

// decode reads the (optional) JSON body into in; it answers 400 and
// returns false when it is unreadable.
func decode(w http.ResponseWriter, r *http.Request, in any) bool {
	if r.Body == nil {
		return true
	}
	if err := json.NewDecoder(r.Body).Decode(in); err != nil && !errors.Is(err, io.EOF) {
		fail(w, http.StatusBadRequest, fmt.Errorf("requête illisible: %w", err))
		return false
	}
	return true
}

func answer(w http.ResponseWriter, out any, err error) {
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	reply(w, out)
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": firstLine(err)})
}

func firstLine(err error) string {
	s, _, _ := strings.Cut(err.Error(), "\n")
	return s
}
