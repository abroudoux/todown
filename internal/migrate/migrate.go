// Package migrate takes over the installation of older todown versions (the
// CLI with its launchd agents and transmission-daemon) the first time the
// new todown runs: state folder, films folder, OpenSubtitles account and
// API key, engine. It runs once (a marker in the new state folder), from the
// host and from the app, before anything creates the new state folder.
package migrate

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/gofrs/flock"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/paths"
	"github.com/abroudoux/todown/internal/secrets"
)

// markerName, in the new state folder, says the migration was done.
const markerName = ".migration-ancienne-version"

// Launchd agents of older versions: the watcher (todown __watch) and the
// former daily list sync.
const (
	watcherLabel = "com.todown.watcher"
	listsLabel   = "com.todown.lists"
)

// ErrLegacyRunning: the watcher of the older todown still runs on the old
// state folder; nothing was changed.
var ErrLegacyRunning = errors.New("l'ancien todown (todown __watch) tourne encore sur l'ancien dossier : arrête-le, puis relance")

// Result says what was taken over. It never holds a secret.
type Result struct {
	Migrated    bool     // an older installation was taken over
	FilmsDir    string   // films folder kept
	Engine      string   // EngineTransmission when switched to it
	Account     bool     // OpenSubtitles account stored
	APIKey      bool     // personal API key stored
	AgentsGone  []string // launchd agents removed
	Warnings    []string // what could not be taken over (nothing blocking)
	Interrupted int      // unfinished films left to Transmission
}

// Options are the seams of Run (tests).
type Options struct {
	GOOS      string                     // runtime.GOOS
	Launchctl func(args ...string) error // runs launchctl
	Remove    func(path string) error    // os.Remove
	LockWait  time.Duration              // how long to wait for the old watcher to stop
	Logf      func(format string, args ...any)
}

// Run migrates an older installation, once. It is a no-op when there is
// nothing to migrate (fresh install, Windows, Linux without old state).
// An error means nothing was taken over and the new state folder must not be
// created yet (the caller should stop).
func Run(logf func(format string, args ...any)) (Result, error) {
	return run(Options{
		GOOS: runtime.GOOS,
		Launchctl: func(args ...string) error {
			return exec.Command("launchctl", args...).Run()
		},
		Remove:   os.Remove,
		LockWait: 15 * time.Second,
		Logf:     logf,
	})
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func run(o Options) (Result, error) {
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	var res Result
	state := paths.StateDir()
	marker := filepath.Join(state, markerName)
	if exists(marker) {
		return res, nil
	}

	// One migration at a time (the app and the host start together).
	if err := os.MkdirAll(paths.ConfigDir(), 0o755); err != nil {
		return res, err
	}
	lock := flock.New(filepath.Join(paths.ConfigDir(), "migration.lock"))
	if err := lock.Lock(); err != nil {
		return res, err
	}
	defer lock.Unlock()
	if exists(marker) {
		return res, nil
	}

	legacy := paths.LegacyStateDir()
	same := filepath.Clean(legacy) == filepath.Clean(state)
	// Where the old folder is the new one (Linux), it is an old one when it
	// exists without the marker.
	legacyState := exists(legacy)
	agents := legacyAgents(o.GOOS)

	if !legacyState && len(agents) == 0 {
		return res, writeMarker(state, marker)
	}
	// A new state folder may already exist without data: made by an app or
	// a command that ran while the migration could not (old watcher still
	// running). It is set aside; one with data is kept, and so is the old one.
	emptyState := false
	if !same && legacyState && exists(state) {
		if hasData(state) || busy(state) {
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"ancien dossier %s conservé : le nouveau dossier %s existe déjà", legacy, state))
			o.Logf("migration: %s", res.Warnings[0])
			return res, nil
		}
		emptyState = true
	}

	// What the old agent knew, read before it is removed.
	env := map[string]string{}
	for _, a := range agents {
		if a.label == watcherLabel {
			env = a.env
		}
	}

	// Stop the old agents (the plists stay until the state has moved), then
	// wait for a running watcher to let go of the old folder.
	stopped := stopAgents(o, agents)
	if legacyState && !same && !waitLegacyIdle(legacy, o.LockWait) {
		restoreAgents(o, stopped)
		return res, ErrLegacyRunning
	}
	if !same {
		aside := state + ".avant-migration"
		fail := func(err error) (Result, error) {
			if emptyState {
				_ = os.Rename(aside, state)
			}
			restoreAgents(o, stopped)
			return res, fmt.Errorf("déplacement de %s vers %s : %w", legacy, state, err)
		}
		if emptyState {
			_ = os.RemoveAll(aside)
			if err := os.Rename(state, aside); err != nil {
				emptyState = false
				return fail(err)
			}
		}
		if err := paths.MigrateLegacy(); err != nil {
			return fail(err)
		}
		if exists(legacy) {
			return fail(errors.New("l'ancien dossier est toujours là"))
		}
		if emptyState {
			_ = os.RemoveAll(aside)
		}
	}
	res.Migrated = true
	if legacyState {
		o.Logf("migration: état repris de %s", legacy)
	}

	takeConfig(o, &res)
	takeCredentials(o, &res, env)
	for _, k := range []string{"TRANSMISSION_URL", "TRANSMISSION_USER", "TRANSMISSION_PASS"} {
		if env[k] != "" {
			res.Warnings = append(res.Warnings, k+" de l'ancien agent launchd non repris : définis-le dans l'environnement si ton Transmission n'est pas celui par défaut")
		}
	}
	removeAgents(o, &res, agents)

	if err := writeMarker(state, marker); err != nil {
		res.Warnings = append(res.Warnings, "marqueur de migration : "+err.Error())
	}
	for _, w := range res.Warnings {
		o.Logf("migration: %s", w)
	}
	return res, nil
}

// hasData reports whether a state folder holds films, lists or settings.
func hasData(dir string) bool {
	for _, name := range []string{"jobs.json", "lists.json", "config.json", "torrents"} {
		if exists(filepath.Join(dir, name)) {
			return true
		}
	}
	return false
}

// busy reports whether a host or watcher runs on the state folder dir.
func busy(dir string) bool {
	for _, name := range []string{"watcher.lock", "serve.lock"} {
		p := filepath.Join(dir, name)
		if !exists(p) {
			continue
		}
		l := flock.New(p)
		ok, err := l.TryLock()
		if err != nil || !ok {
			return true
		}
		l.Unlock()
	}
	return false
}

func writeMarker(state, marker string) error {
	if err := os.MkdirAll(state, 0o755); err != nil {
		return err
	}
	return os.WriteFile(marker, []byte(time.Now().Format(time.RFC3339)+"\n"), 0o644)
}

// takeConfig keeps films_dir (Load reads the old config.json moved with the
// state) in the new config file, and switches to Transmission while films
// queued by the old todown (no Source) are unfinished: they live in
// transmission-daemon.
func takeConfig(o Options, res *Result) {
	_, statErr := os.Stat(filepath.Join(paths.ConfigDir(), "config.json"))
	c := config.Load()
	save := errors.Is(statErr, fs.ErrNotExist) && c != (config.Config{})

	list, err := jobs.List()
	if err != nil {
		res.Warnings = append(res.Warnings, "liste des films illisible : "+err.Error())
	}
	for _, j := range list {
		if (j.State == jobs.Pending || j.State == jobs.Running) && j.Source == "" {
			res.Interrupted++
		}
	}
	if res.Interrupted > 0 && c.EngineName() != config.EngineTransmission {
		c.Engine = config.EngineTransmission
		res.Engine = config.EngineTransmission
		save = true
	}
	res.FilmsDir = c.FilmsDir
	if !save {
		return
	}
	if err := config.Save(c); err != nil {
		res.Warnings = append(res.Warnings, "réglages non enregistrés : "+err.Error())
		return
	}
	if c.FilmsDir != "" {
		o.Logf("migration: dossier des films repris (%s)", c.FilmsDir)
	}
	if res.Engine != "" {
		o.Logf("migration: %d film(s) en cours dans transmission-daemon, moteur Transmission choisi", res.Interrupted)
	}
}

// takeCredentials stores the OpenSubtitles account and API key of the old
// todown (environment first, then the old agent), unless already stored.
// The values are never logged.
func takeCredentials(o Options, res *Result, env map[string]string) {
	get := func(k string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return env[k]
	}
	user, pass := get("OPENSUBTITLES_USERNAME"), get("OPENSUBTITLES_PASSWORD")
	if user != "" && pass != "" && !secrets.HasOpenSubtitles() {
		if err := secrets.SetOpenSubtitles(user, pass); err != nil {
			res.Warnings = append(res.Warnings, "compte OpenSubtitles non enregistré : "+err.Error())
		} else {
			res.Account = true
			o.Logf("migration: compte OpenSubtitles enregistré")
		}
	}
	if key := get("OPENSUBTITLES_API_KEY"); key != "" && secrets.APIKey() == "" {
		if err := secrets.SetAPIKey(key); err != nil {
			res.Warnings = append(res.Warnings, "clé API OpenSubtitles non enregistrée : "+err.Error())
		} else {
			res.APIKey = true
			o.Logf("migration: clé API OpenSubtitles personnelle enregistrée")
		}
	}
}

// agent is a launchd agent of an older todown.
type agent struct {
	label, path string
	env         map[string]string
}

func agentPath(label string) string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist")
}

// legacyAgents lists the agents of older versions (macOS only). The watcher
// counts only when it runs `__watch`: `todown install` of this version
// writes the same label with `__serve`, which is kept.
func legacyAgents(goos string) []agent {
	if goos != "darwin" {
		return nil
	}
	var out []agent
	for _, label := range []string{watcherLabel, listsLabel} {
		p := agentPath(label)
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		args, env := parsePlist(data)
		if label == watcherLabel && !slices.Contains(args, "__watch") {
			continue
		}
		out = append(out, agent{label: label, path: p, env: env})
	}
	return out
}

func domain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

// stopAgents unloads the agents (bootout fails harmlessly when not loaded).
func stopAgents(o Options, agents []agent) []agent {
	for _, a := range agents {
		_ = o.Launchctl("bootout", domain()+"/"+a.label)
	}
	return agents
}

// restoreAgents loads again the agents stopped before a failed move.
func restoreAgents(o Options, agents []agent) {
	for _, a := range agents {
		_ = o.Launchctl("bootstrap", domain(), a.path)
	}
}

func removeAgents(o Options, res *Result, agents []agent) {
	for _, a := range agents {
		_ = o.Launchctl("bootout", domain()+"/"+a.label)
		if err := o.Remove(a.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			res.Warnings = append(res.Warnings, "agent launchd "+a.label+" non retiré : "+err.Error())
			continue
		}
		res.AgentsGone = append(res.AgentsGone, a.label)
		o.Logf("migration: agent launchd %s retiré", a.label)
	}
}

// waitLegacyIdle waits until no old watcher holds its lock in dir.
func waitLegacyIdle(dir string, wait time.Duration) bool {
	l := flock.New(filepath.Join(dir, "watcher.lock"))
	deadline := time.Now().Add(wait)
	for {
		if ok, err := l.TryLock(); err == nil && ok {
			l.Unlock()
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// plistNode is any element of a property list.
type plistNode struct {
	XMLName xml.Name
	Text    string      `xml:",chardata"`
	Nodes   []plistNode `xml:",any"`
}

// parsePlist returns ProgramArguments and EnvironmentVariables of a launchd
// plist; a malformed one gives nothing.
func parsePlist(data []byte) (args []string, env map[string]string) {
	env = map[string]string{}
	var doc struct {
		Dict plistNode `xml:"dict"`
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false
	if err := d.Decode(&doc); err != nil {
		return nil, env
	}
	pairs := func(n plistNode, fn func(key string, v plistNode)) {
		for i := 0; i+1 < len(n.Nodes); i++ {
			if n.Nodes[i].XMLName.Local == "key" {
				fn(n.Nodes[i].Text, n.Nodes[i+1])
				i++
			}
		}
	}
	pairs(doc.Dict, func(key string, v plistNode) {
		switch key {
		case "ProgramArguments":
			for _, s := range v.Nodes {
				if s.XMLName.Local == "string" {
					args = append(args, s.Text)
				}
			}
		case "EnvironmentVariables":
			pairs(v, func(k string, s plistNode) {
				if s.XMLName.Local == "string" {
					env[k] = s.Text
				}
			})
		}
	})
	return args, env
}
