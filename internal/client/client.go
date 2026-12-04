// Package client talks to todown's host process (package server): the CLI
// and the desktop app are its clients. Connect starts the host when none
// answers.
package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/abroudoux/todown/internal/core"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/lists"
	"github.com/abroudoux/todown/internal/server"
	"github.com/abroudoux/todown/internal/setup"
	"github.com/abroudoux/todown/internal/version"
)

// ErrNotRunning means no host answers (no serve.json, or a stale one).
var ErrNotRunning = errors.New("l'hôte todown ne tourne pas")

var (
	// StartHost starts the host in the background. The CLI replaces it on
	// macOS to let launchd start it when its agent is installed.
	StartHost = Spawn
	// StartTimeout is how long Connect waits for a host it started.
	StartTimeout = 10 * time.Second
	// RequireVersion: when set (the desktop app sets its own version),
	// Connect replaces an older host (or a dev build): it asks it to stop
	// (POST /shutdown, graceful: downloads go on in the new host) and starts
	// its own. A newer host is kept. "dev" requires nothing, so dev builds
	// never restart each other.
	RequireVersion string
	// StopTimeout is how long Connect waits for a host of another version
	// to stop.
	StopTimeout = 10 * time.Second
	// restartEvery: Connect starts the host again that often while none
	// answers and the lock is free.
	restartEvery = time.Second
)

// Client is a connection to the host. When the host it reached is gone
// (stopped while idle, or restarted), a request reconnects once through
// Connect, which starts a new host if needed.
type Client struct {
	mu      sync.Mutex // guards info, base and version
	info    server.Info
	base    string
	version string
	http    *http.Client
}

// Error is a failure reported by the host: Msg is its {"error"} message.
type Error struct {
	Status int
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

// Port is the host's port.
func (c *Client) Port() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.info.Port
}

// Version is the host's build version ("" for a host older than versions).
func (c *Client) Version() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.version
}

// Dial connects to the running host, without starting one.
func Dial(ctx context.Context) (*Client, error) {
	info, err := server.ReadInfo()
	if err != nil || info.Port <= 0 || info.Token == "" {
		return nil, ErrNotRunning
	}
	c := &Client{info: info, base: "http://127.0.0.1:" + strconv.Itoa(info.Port) + "/", http: &http.Client{}}
	pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	resp, err := c.try(pctx, "GET", "ping", nil) // no reconnection: this is the check
	if err == nil {
		var p struct {
			Version string `json:"version"`
		}
		if resp.StatusCode != http.StatusOK {
			err = hostError(resp.StatusCode, nil)
		} else if json.NewDecoder(resp.Body).Decode(&p) == nil {
			c.version = p.Version
		}
		resp.Body.Close()
	}
	if err != nil {
		return nil, ErrNotRunning // stale serve.json: dead host, or the port is someone else's
	}
	return c, nil
}

// Connect connects to the host and starts it (todown __serve, detached)
// when none answers, waiting up to StartTimeout for it.
//
// A host may be stopping (idle) when Connect arrives: it no longer answers
// but still holds the single-instance lock for a moment, so a host started
// then exits at once. Connect therefore starts one again, every second,
// while none answers and the lock is free (the lock makes extra starts
// harmless).
//
// With RequireVersion, the host that answers after the start is checked
// once more: an older todown may have taken the lock first (an old launchd
// agent). It is asked to stop and the bundled host started again; if an
// older host still answers, Connect fails rather than use it.
func Connect(ctx context.Context) (*Client, error) {
	c, err := connect(ctx)
	if err != nil || !olderHost(c.version) {
		return c, err
	}
	if err := c.stopHost(ctx); err != nil {
		return nil, err
	}
	if c, err = connect(ctx); err != nil || !olderHost(c.version) {
		return c, err
	}
	return nil, fmt.Errorf("le todown lancé est en version %s alors que l'app attend %s : réinstalle l'app", shownVersion(c.version), RequireVersion)
}

func connect(ctx context.Context) (*Client, error) {
	if c, err := Dial(ctx); err == nil {
		if !olderHost(c.version) {
			return c, nil
		}
		if err := c.stopHost(ctx); err != nil {
			return nil, err
		}
	}
	if err := StartHost(); err != nil {
		return nil, fmt.Errorf("lancement de l'hôte todown: %w", err)
	}
	deadline := time.Now().Add(StartTimeout)
	lastStart := time.Now()
	for {
		if c, err := Dial(ctx); err == nil {
			return c, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if time.Now().After(deadline) {
			break
		}
		if time.Since(lastStart) >= restartEvery && !core.WatcherRunning() {
			lastStart = time.Now()
			if err := StartHost(); err != nil {
				return nil, fmt.Errorf("lancement de l'hôte todown: %w", err)
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if core.WatcherRunning() {
		// The lock is held by a process that does not serve: a host taking
		// long to stop, or the watcher of an older todown, which stops by
		// itself once its downloads are over.
		return nil, errors.New("un autre processus todown tient le verrou sans répondre (hôte en cours d'arrêt, ou suivi d'une ancienne version qui s'arrêtera à la fin de ses téléchargements) : réessaie dans un instant (pid dans " + filepath.Join(jobs.Dir(), "watcher.pid") + ")")
	}
	return nil, fmt.Errorf("l'hôte todown n'a pas démarré en %s (journal: %s)", StartTimeout, jobs.LogPath())
}

// olderHost reports whether a host of version v must be replaced: it is
// older than RequireVersion, or a dev build while the app is a release.
// A newer host is kept.
func olderHost(v string) bool {
	return RequireVersion != "" && !version.IsDev(RequireVersion) && version.Compare(v, RequireVersion) < 0
}

func shownVersion(v string) string {
	if v == "" {
		return "ancienne"
	}
	return v
}

// stopHost asks the host (of another version) to stop and waits until it
// no longer answers.
func (c *Client) stopHost(ctx context.Context) error {
	v := shownVersion(c.version)
	return c.shutdown(ctx, fmt.Errorf("une autre version de todown (%s) tourne déjà et ne s'arrête pas : quitte-la (ou attends la fin de ses téléchargements) puis réessaie", v))
}

// Shutdown asks the host to stop and waits until it no longer answers.
func (c *Client) Shutdown(ctx context.Context) error {
	return c.shutdown(ctx, errors.New("todown ne s'arrête pas : quitte-le puis réessaie"))
}

func (c *Client) shutdown(ctx context.Context, refused error) error {
	sctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	resp, err := c.try(sctx, "POST", "shutdown", nil)
	cancel()
	if err != nil {
		return refused
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return refused
	}
	deadline := time.Now().Add(StopTimeout)
	for {
		if _, err := Dial(ctx); err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(deadline) {
			return refused
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// HostExe is the todown executable Spawn starts; "" means this executable
// (the CLI and the desktop app are their own host: one binary).
var HostExe string

// Spawn starts `todown __serve` (HostExe, or this executable) in the
// background, detached from the terminal, its output going to todown.log.
// A second host exits at once (single-instance lock), so it is safe to call.
func Spawn() error {
	exe := HostExe
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(jobs.Dir(), 0o755); err != nil {
		return err
	}
	logf, err := os.OpenFile(jobs.LogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer logf.Close()
	cmd := exec.Command(exe, "__serve")
	cmd.Stdin = nil
	cmd.Stdout, cmd.Stderr = logf, logf
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// Call sends a request and returns the raw JSON answer (the same bytes as
// `todown json …` prints). A failure of the host is an *Error.
func (c *Client) Call(ctx context.Context, method, route string, in any) ([]byte, error) {
	resp, err := c.send(ctx, method, route, in)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, hostError(resp.StatusCode, body)
	}
	return body, nil
}

// send sends a request. When the host does not answer (it stopped since,
// e.g. idle), it reconnects once through Connect and sends it again: every
// route can be replayed (adding the same film again replaces it, removing
// one already gone succeeds).
func (c *Client) send(ctx context.Context, method, route string, in any) (*http.Response, error) {
	var body []byte
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = b
	}
	resp, err := c.try(ctx, method, route, body)
	if err == nil || ctx.Err() != nil {
		return resp, err
	}
	nc, cerr := Connect(ctx)
	if cerr != nil {
		return nil, fmt.Errorf("hôte todown injoignable: %w", err)
	}
	c.mu.Lock()
	c.info, c.base, c.version = nc.info, nc.base, nc.version
	c.mu.Unlock()
	return c.try(ctx, method, route, body)
}

func (c *Client) try(ctx context.Context, method, route string, body []byte) (*http.Response, error) {
	c.mu.Lock()
	base, token := c.base, c.info.Token
	c.mu.Unlock()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+route, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("hôte todown injoignable: %w", err)
	}
	return resp, nil
}

func hostError(status int, body []byte) error {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		return &Error{Status: status, Msg: e.Error}
	}
	return &Error{Status: status, Msg: fmt.Sprintf("réponse inattendue de l'hôte (%d)", status)}
}

// do is Call decoding the answer into out (may be nil).
func (c *Client) do(ctx context.Context, method, route string, in, out any) error {
	raw, err := c.Call(ctx, method, route, in)
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// Ping tells the host a client is there (the app calls it every 30 s).
func (c *Client) Ping(ctx context.Context) error { return c.do(ctx, "GET", "ping", nil, nil) }

func (c *Client) Status(ctx context.Context) (core.APIStatus, error) {
	var s core.APIStatus
	return s, c.do(ctx, "GET", "status", nil, &s)
}

func (c *Client) Resolve(ctx context.Context, link string) (core.APIResolved, error) {
	var r core.APIResolved
	return r, c.do(ctx, "POST", "resolve", map[string]string{"link": link}, &r)
}

// AddOptions are the optional settings of Add.
type AddOptions struct {
	OutDir     string // "" = the films folder
	UploadKBps *int   // nil = the host's default
}

func (c *Client) Add(ctx context.Context, link, hash string, o AddOptions) (core.APIJob, error) {
	var j core.APIJob
	in := map[string]any{"link": link, "hash": hash}
	if o.OutDir != "" {
		in["out_dir"] = o.OutDir
	}
	if o.UploadKBps != nil {
		in["upload_kbps"] = *o.UploadKBps
	}
	return j, c.do(ctx, "POST", "add", in, &j)
}

func (c *Client) Remove(ctx context.Context, hash string) error {
	return c.do(ctx, "POST", "remove", map[string]string{"hash": hash}, nil)
}

func (c *Client) Pause(ctx context.Context, hash string, pause bool) error {
	route := "resume"
	if pause {
		route = "pause"
	}
	return c.do(ctx, "POST", route, map[string]string{"hash": hash}, nil)
}

func (c *Client) PauseAll(ctx context.Context, pause bool) error {
	route := "resume-all"
	if pause {
		route = "pause-all"
	}
	return c.do(ctx, "POST", route, nil, nil)
}

func (c *Client) Delete(ctx context.Context, hashes ...string) (core.DeleteResult, error) {
	var r core.DeleteResult
	return r, c.do(ctx, "POST", "delete-many", map[string]any{"hashes": hashes}, &r)
}

// ImportList starts downloading a list in the host and returns at once.
// skip leaves films (slugs) out; nil leaves out those left out last time.
func (c *Client) ImportList(ctx context.Context, link, parent string, skip []string) error {
	return c.do(ctx, "POST", "list-import", map[string]any{"link": link, "parent": parent, "skip": skip}, nil)
}

// ImportListWait downloads a list and returns its report once every film
// is started.
func (c *Client) ImportListWait(ctx context.Context, link, parent string) (lists.Report, error) {
	var r lists.Report
	return r, c.do(ctx, "POST", "list-import", map[string]any{"link": link, "parent": parent, "wait": true}, &r)
}

func (c *Client) FilmsDir(ctx context.Context) (string, error) {
	var r map[string]string
	err := c.do(ctx, "GET", "films-dir", nil, &r)
	return r["films_dir"], err
}

func (c *Client) SetFilmsDir(ctx context.Context, dir string) (string, error) {
	var r map[string]string
	err := c.do(ctx, "POST", "films-dir", map[string]string{"dir": dir}, &r)
	return r["films_dir"], err
}

func (c *Client) Missing(ctx context.Context) (core.APIMissingReport, error) {
	var r core.APIMissingReport
	return r, c.do(ctx, "GET", "missing", nil, &r)
}

func (c *Client) ClearMissing(ctx context.Context) error {
	return c.do(ctx, "POST", "missing-clear", nil, nil)
}

func (c *Client) RemoveMissing(ctx context.Context, ids ...string) error {
	return c.do(ctx, "POST", "missing-remove", map[string]any{"ids": ids}, nil)
}

// AddMissing downloads the film id of « Non téléchargés » (list link + "/"
// + slug) with the version hash, into its list folder.
func (c *Client) AddMissing(ctx context.Context, id, hash string) (core.APIJob, error) {
	var j core.APIJob
	return j, c.do(ctx, "POST", "missing-add", map[string]string{"id": id, "hash": hash}, &j)
}

// OpenTorrent starts the analysis of the .torrent at path in the host
// (a path of this computer: the host runs on it).
func (c *Client) OpenTorrent(ctx context.Context, path string) (core.APITorrentPreview, error) {
	var p core.APITorrentPreview
	return p, c.do(ctx, "POST", "torrent/open", map[string]string{"path": path}, &p)
}

// TorrentPreview is where the analysis of an opened torrent stands.
func (c *Client) TorrentPreview(ctx context.Context, hash string) (core.APITorrentPreview, error) {
	var p core.APITorrentPreview
	return p, c.do(ctx, "GET", "torrent/preview?hash="+url.QueryEscape(hash), nil, &p)
}

// StartTorrent downloads an analysed torrent into outDir ("" = the films
// folder), as the film of the Letterboxd link letterboxd when given.
func (c *Client) StartTorrent(ctx context.Context, hash, outDir, letterboxd string) (core.APIJob, error) {
	var j core.APIJob
	in := map[string]string{"hash": hash, "out_dir": outDir, "letterboxd": letterboxd}
	return j, c.do(ctx, "POST", "torrent/start", in, &j)
}

// CancelTorrent ends the analysis of an opened torrent and removes it.
func (c *Client) CancelTorrent(ctx context.Context, hash string) error {
	return c.do(ctx, "POST", "torrent/cancel", map[string]string{"hash": hash}, nil)
}

// Clean forgets the finished and failed films; it returns how many.
func (c *Client) Clean(ctx context.Context) (int, error) {
	var r map[string]int
	err := c.do(ctx, "POST", "clean", nil, &r)
	return r["removed"], err
}

// Retry puts the failed films back in the queue; it returns how many.
func (c *Client) Retry(ctx context.Context) (int, error) {
	var r map[string]int
	err := c.do(ctx, "POST", "retry", nil, &r)
	return r["retried"], err
}

func (c *Client) SetupState(ctx context.Context) (setup.SetupState, error) {
	var s setup.SetupState
	return s, c.do(ctx, "GET", "setup/state", nil, &s)
}

// InstallMissing installs the missing tools in the host; progress (may be
// nil) receives each tool's bytes as the host streams them.
func (c *Client) InstallMissing(ctx context.Context, progress func(tool string, done, total int64)) error {
	return c.install(ctx, nil, progress)
}

// ReinstallTools downloads again every tool published for this platform
// (settings « Réinstaller »).
func (c *Client) ReinstallTools(ctx context.Context, progress func(tool string, done, total int64)) error {
	return c.install(ctx, map[string]bool{"force": true}, progress)
}

func (c *Client) install(ctx context.Context, in any, progress func(tool string, done, total int64)) error {
	resp, err := c.send(ctx, "POST", "setup/install", in)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		body, _ := io.ReadAll(resp.Body)
		return hostError(resp.StatusCode, body)
	}
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		var p server.Progress
		if err := json.Unmarshal(sc.Bytes(), &p); err != nil {
			return fmt.Errorf("réponse illisible de l'hôte: %w", err)
		}
		switch {
		case p.Error != "":
			return &Error{Status: resp.StatusCode, Msg: p.Error}
		case p.OK:
			return nil
		case progress != nil:
			progress(p.Tool, p.Done, p.Total)
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return errors.New("installation interrompue (l'hôte s'est arrêté ?)")
}

func (c *Client) SetupFilmsDir(ctx context.Context, dir string) (string, error) {
	var r map[string]string
	err := c.do(ctx, "POST", "setup/films-dir", map[string]string{"dir": dir}, &r)
	return r["films_dir"], err
}

// SetOpenSubtitles checks and stores the account; key ("" to keep the
// current one) is the user's own API key.
func (c *Client) SetOpenSubtitles(ctx context.Context, key, user, pass string) error {
	return c.do(ctx, "POST", "setup/opensubtitles", map[string]string{"api_key": key, "user": user, "pass": pass}, nil)
}

func (c *Client) SkipOpenSubtitles(ctx context.Context) error {
	return c.do(ctx, "POST", "setup/opensubtitles/skip", nil, nil)
}

func (c *Client) FinishSetup(ctx context.Context) error {
	return c.do(ctx, "POST", "setup/finish", nil, nil)
}

// ClearOpenSubtitles forgets the stored OpenSubtitles account.
func (c *Client) ClearOpenSubtitles(ctx context.Context) error {
	return c.do(ctx, "POST", "setup/opensubtitles/clear", nil, nil)
}

// ClearAPIKey forgets the personal OpenSubtitles API key.
func (c *Client) ClearAPIKey(ctx context.Context) error {
	return c.do(ctx, "POST", "setup/opensubtitles/apikey/clear", nil, nil)
}

// SetEngine chooses the download engine ("embedded" or "transmission"),
// used from the host's next start.
func (c *Client) SetEngine(ctx context.Context, engine string) error {
	return c.do(ctx, "POST", "setup/engine", map[string]string{"engine": engine}, nil)
}

// Restart stops the host gracefully (POST /shutdown) and starts a new one,
// which reads the settings again (a new download engine). The client then
// talks to the new host.
func (c *Client) Restart(ctx context.Context) error {
	if err := c.stopHost(ctx); err != nil {
		return errors.New("l'hôte todown ne s'arrête pas pour changer de moteur : réessaie dans un instant")
	}
	nc, err := Connect(ctx)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.info, c.base, c.version = nc.info, nc.base, nc.version
	c.mu.Unlock()
	return nil
}
