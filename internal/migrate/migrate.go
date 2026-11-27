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
	"github.com/abroudoux/todown/internal/version"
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
var ErrLegacyRunning = errors.New(`l'ancien todown (todown __watch) tourne encore sur l'ancien dossier : attends la fin de la conversion en cours, ou arrête-le avec : pkill -f "todown __watch", puis relance todown`)

// StoppingMessage is shown while waiting for the old watcher to stop.
const StoppingMessage = "Arrêt de l'ancien suivi de todown…"

// Result says what was taken over. It never holds a secret.
type Result struct {
	Migrated    bool     // an older installation was taken over
	Skipped     string   // why the migration did not run at all (dev build, TODOWN_NO_MIGRATE)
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
	Progress  func(message string) // what is going on, for the user (may be nil)
	Version   string               // version of this build (version.Version)
}

// launchd gives a stopping agent ExitTimeOut (20 s) before killing it.
const defaultLockWait = 25 * time.Second

// Run migrates an older installation, once. It is a no-op when there is
// nothing to migrate (fresh install, Windows, Linux without old state).
// Only a published release (exactly 1.2.3) migrates: dev builds, snapshots,
// pre-releases and "+…" builds would move the state of the developer's daily
// todown, unless TODOWN_MIGRATE=1; TODOWN_NO_MIGRATE=1
// turns the migration off for any build.
// An error means nothing was taken over and the new state folder must not be
// created yet (the caller should stop). progress may be nil.
func Run(logf func(format string, args ...any), progress func(message string)) (Result, error) {
	return gated(Options{
		GOOS: runtime.GOOS,
		Launchctl: func(args ...string) error {
			return exec.Command("launchctl", args...).Run()
		},
		Remove:   os.Remove,
		LockWait: defaultLockWait,
		Logf:     logf,
		Progress: progress,
		Version:  version.Version,
	})
}

// SkipReason says why this build must not migrate ("" when it may).
func SkipReason(v string) string {
	if os.Getenv("TODOWN_NO_MIGRATE") == "1" {
		return "migration désactivée (TODOWN_NO_MIGRATE=1)"
	}
	if !version.IsRelease(v) && os.Getenv("TODOWN_MIGRATE") != "1" {
		return "version de développement (" + shownDev(v) + ") : pas de migration (TODOWN_MIGRATE=1 pour la forcer)"
	}
	return ""
}

func gated(o Options) (Result, error) {
	if why := SkipReason(o.Version); why != "" {
		if o.Logf != nil {
			o.Logf("migration: %s", why)
		}
		return Result{Skipped: why}, nil
	}
	return run(o)
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func run(o Options) (Result, error) {
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	if o.Progress == nil {
		o.Progress = func(string) {}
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

	// What the old agent knew, read before it is removed.
	env := map[string]string{}
	for _, a := range agents {
		if a.label == watcherLabel {
			env = a.env
		}
	}
	// The old agent used its own state folder: not taken over, and the old
	// agents are left running on it. Repeated at each launch.
	if d := env["TODOWN_STATE_DIR"]; d != "" && filepath.Clean(d) != filepath.Clean(state) {
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"L'ancien agent launchd de todown utilise son propre dossier (TODOWN_STATE_DIR=%s) : rien n'a été repris et l'ancien agent est laissé en place. Pour basculer : arrête-le (todown uninstall avec l'ancien todown), copie ce dossier vers %s, puis relance.", d, state))
		o.Logf("migration: %s", res.Warnings[0])
		return res, nil
	}

	// A new state folder may already exist without data: made by an app or
	// a command that ran while the migration could not (old watcher still
	// running). It is set aside; one with data is kept, and so is the old
	// one: the user is told at each launch.
	emptyState := false
	if !same && legacyState && exists(state) {
		if hasData(state) || busy(state) {
			res.Warnings = append(res.Warnings, ConflictWarning(legacy, state))
			o.Logf("migration: %s", res.Warnings[0])
			return res, nil
		}
		emptyState = true
	}

	// Stop the old agents (the plists stay until the state has moved), then
	// wait for a running watcher to let go of the old folder.
	stopped := stopAgents(o, agents)
	if legacyState && !same && !waitLegacyIdle(legacy, o.LockWait, o.Progress) {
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
	takeTransmission(o, &res, env)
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

// ConflictWarning tells the user that the old installation was left alone
// because the new state folder already holds data, and what to do.
func ConflictWarning(legacy, state string) string {
	return fmt.Sprintf("Une ancienne installation de todown existe encore dans %s, mais le nouveau dossier %s contient déjà des données : rien n'a été repris. "+
		"Pour reprendre l'ancienne, quitte todown, déplace ou supprime %s, puis relance todown. "+
		"Pour garder la nouvelle, supprime %s (et les anciens agents launchd com.todown.watcher et com.todown.lists sur macOS).",
		legacy, state, state, legacy)
}

// takeTransmission keeps the address and login of transmission-daemon set in
// the old agent: the address in the config, the login with the secrets
// (unless already set). The environment still wins over both.
func takeTransmission(o Options, res *Result, env map[string]string) {
	if u := env["TRANSMISSION_URL"]; u != "" {
		c := config.Load()
		if c.TransmissionURL == "" {
			c.TransmissionURL = u
			if err := config.Save(c); err != nil {
				res.Warnings = append(res.Warnings, "adresse de Transmission non enregistrée : "+err.Error())
			} else {
				o.Logf("migration: adresse de Transmission reprise")
			}
		}
	}
	user, pass := env["TRANSMISSION_USER"], env["TRANSMISSION_PASS"]
	if user == "" && pass == "" {
		return
	}
	if u, p := secrets.Transmission(); u != "" || p != "" {
		return
	}
	if err := secrets.SetTransmission(user, pass); err != nil {
		res.Warnings = append(res.Warnings, "identifiants de Transmission non enregistrés : "+err.Error())
		return
	}
	o.Logf("migration: identifiants de Transmission enregistrés")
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
func waitLegacyIdle(dir string, wait time.Duration, progress func(string)) bool {
	l := flock.New(filepath.Join(dir, "watcher.lock"))
	deadline := time.Now().Add(wait)
	for told := false; ; told = true {
		if ok, err := l.TryLock(); err == nil && ok {
			l.Unlock()
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		if !told {
			progress(StoppingMessage)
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

func shownDev(v string) string {
	if v == "" {
		return "dev"
	}
	return v
}
