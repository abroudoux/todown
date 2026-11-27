package migrate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/zalando/go-keyring"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/paths"
	"github.com/abroudoux/todown/internal/secrets"
)

const (
	testUser = "legacy-user"
	testPass = "legacy-pass-ne-pas-logger"
	testKey  = "legacy-apikey-ne-pas-logger"
)

// fakeHome points every lookup (HOME, XDG, state folder, keyring) at a temp
// folder: the real HOME, LaunchAgents and keychain are never touched.
func fakeHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	// A new state folder distinct from the legacy one on every OS.
	t.Setenv("TODOWN_STATE_DIR", filepath.Join(home, "newconfig", "todown", "state"))
	for _, k := range []string{"OPENSUBTITLES_API_KEY", "OPENSUBTITLES_USERNAME", "OPENSUBTITLES_PASSWORD",
		"TRANSMISSION_URL", "TRANSMISSION_USER", "TRANSMISSION_PASS", "TODOWN_MIGRATE", "TODOWN_NO_MIGRATE"} {
		t.Setenv(k, "")
	}
	keyring.MockInit()
	return home
}

// fakeLaunchctl records the launchctl calls; it never runs the real one.
type fakeLaunchctl struct {
	calls []string
	// removed: the plists deleted, and whether the legacy state folder was
	// already gone (moved) at that moment.
	removed    []string
	legacyGone []bool
}

func (f *fakeLaunchctl) run(args ...string) error {
	f.calls = append(f.calls, strings.Join(args, " "))
	if args[0] == "bootout" {
		return errors.New("not loaded") // harmless, as with the real one
	}
	return nil
}

func (f *fakeLaunchctl) remove(path string) error {
	_, err := os.Stat(paths.LegacyStateDir())
	f.removed = append(f.removed, filepath.Base(path))
	f.legacyGone = append(f.legacyGone, errors.Is(err, fs.ErrNotExist))
	return os.Remove(path)
}

func options(f *fakeLaunchctl, logs *[]string) Options {
	return Options{
		GOOS:      "darwin",
		Launchctl: f.run,
		Remove:    f.remove,
		LockWait:  200 * time.Millisecond,
		Logf:      func(format string, a ...any) { *logs = append(*logs, fmt.Sprintf(format, a...)) },
	}
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func legacyPlist(home, args string, env map[string]string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>com.todown.watcher</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + home + `/.local/bin/todown</string>
		<string>` + args + `</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>StartInterval</key>
	<integer>1800</integer>
	<key>EnvironmentVariables</key>
	<dict>
`)
	for k, v := range env {
		b.WriteString("\t\t<key>" + k + "</key>\n\t\t<string>" + v + "</string>\n")
	}
	b.WriteString("\t</dict>\n</dict>\n</plist>\n")
	return b.String()
}

func plistAt(home, label string) string {
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist")
}

// legacyInstall writes the state folder and agents of the old todown.
func legacyInstall(t *testing.T, home string, jobsJSON string) {
	t.Helper()
	legacy := filepath.Join(home, ".local", "state", "todown")
	write(t, filepath.Join(legacy, "jobs.json"), jobsJSON)
	write(t, filepath.Join(legacy, "lists.json"), `{"importing":{},"last":{},"missing":{},"parents":{}}`)
	write(t, filepath.Join(legacy, "config.json"), `{"films_dir": "/Volumes/Films"}`)
	write(t, filepath.Join(legacy, "todown.log"), "2026-11-01 ancien journal\n")
	write(t, plistAt(home, "com.todown.watcher"), legacyPlist(home, "__watch", map[string]string{
		"HOME":                   home,
		"OPENSUBTITLES_API_KEY":  testKey,
		"OPENSUBTITLES_USERNAME": testUser,
		"OPENSUBTITLES_PASSWORD": testPass,
	}))
	write(t, plistAt(home, "com.todown.lists"), legacyPlist(home, "__lists", nil))
}

const unfinishedJobs = `[
 {"hash":"aaa","title":"Matrix","year":1999,"imdb_id":"tt0133093","out_dir":"/Volumes/Films","state":"en attente","added":"2026-11-01T10:00:00Z","updated":"2026-11-01T10:00:00Z"},
 {"hash":"bbb","title":"Alien","year":1979,"imdb_id":"tt0078748","out_dir":"/Volumes/Films","state":"terminé","output":"/Volumes/Films/(1979) Alien - 1h57.mkv","added":"2026-10-01T10:00:00Z","updated":"2026-10-02T10:00:00Z"}
]`

const finishedJobs = `[
 {"hash":"bbb","title":"Alien","year":1979,"imdb_id":"tt0078748","out_dir":"/Volumes/Films","state":"terminé","output":"/Volumes/Films/(1979) Alien - 1h57.mkv","added":"2026-10-01T10:00:00Z","updated":"2026-10-02T10:00:00Z"},
 {"hash":"ccc","title":"Heat","year":1995,"out_dir":"/Volumes/Films","state":"échec","error":"pas de sous-titres","added":"2026-10-01T10:00:00Z","updated":"2026-10-02T10:00:00Z"}
]`

func TestMigrateFromLegacy(t *testing.T) {
	home := fakeHome(t)
	legacyInstall(t, home, unfinishedJobs)
	f := &fakeLaunchctl{}
	var logs []string

	res, err := run(options(f, &logs))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Migrated {
		t.Fatalf("res = %+v", res)
	}

	// State moved.
	if _, err := os.Stat(paths.LegacyStateDir()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ancien dossier encore là: %v", err)
	}
	list, err := jobs.List()
	if err != nil || len(list) != 2 || list[0].Title != "Matrix" || list[0].State != jobs.Pending {
		t.Fatalf("jobs = %+v err = %v", list, err)
	}
	if _, err := os.Stat(filepath.Join(paths.StateDir(), "lists.json")); err != nil {
		t.Fatalf("lists.json: %v", err)
	}

	// films_dir kept, in the new config file; Transmission keeps the
	// unfinished Source-less job.
	data, err := os.ReadFile(filepath.Join(paths.ConfigDir(), "config.json"))
	if err != nil {
		t.Fatalf("config.json pas écrit au nouvel endroit: %v", err)
	}
	var c config.Config
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	if c.FilmsDir != "/Volumes/Films" || c.Engine != config.EngineTransmission {
		t.Fatalf("config = %+v", c)
	}
	if res.Engine != config.EngineTransmission {
		t.Fatalf("res.Engine = %q", res.Engine)
	}

	// Credentials stored.
	if u, p, err := secrets.OpenSubtitles(); err != nil || u != testUser || p != testPass {
		t.Fatalf("compte = %q %q %v", u, p, err)
	}
	if k := secrets.APIKey(); k != testKey {
		t.Fatalf("clé = %q", k)
	}

	// Legacy agents stopped and removed, after the move.
	for _, label := range []string{"com.todown.watcher", "com.todown.lists"} {
		if _, err := os.Stat(plistAt(home, label)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s encore là: %v", label, err)
		}
		found := false
		for _, c := range f.calls {
			if strings.HasPrefix(c, "bootout gui/") && strings.HasSuffix(c, "/"+label) {
				found = true
			}
		}
		if !found {
			t.Fatalf("pas de bootout de %s: %v", label, f.calls)
		}
	}

	// Never logged, never written anywhere but the keyring.
	assertNoSecret(t, home, logs, res)

	// Marker written; a second run does nothing.
	if _, err := os.Stat(filepath.Join(paths.StateDir(), markerName)); err != nil {
		t.Fatalf("marqueur: %v", err)
	}
}

func assertNoSecret(t *testing.T, home string, logs []string, res Result) {
	t.Helper()
	all := strings.Join(logs, "\n") + fmt.Sprintf("%+v", res)
	for _, s := range []string{testPass, testKey} {
		if strings.Contains(all, s) {
			t.Fatalf("secret dans les journaux ou le résultat: %s", all)
		}
	}
	filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, _ := os.ReadFile(p)
		for _, s := range []string{testPass, testKey} {
			if strings.Contains(string(b), s) {
				t.Errorf("secret écrit dans %s", p)
			}
		}
		return nil
	})
}

func TestMigrateIsIdempotent(t *testing.T) {
	home := fakeHome(t)
	legacyInstall(t, home, finishedJobs)
	f := &fakeLaunchctl{}
	var logs []string
	if _, err := run(options(f, &logs)); err != nil {
		t.Fatal(err)
	}

	// Things the second run must leave alone.
	secrets.ClearOpenSubtitles()
	legacyInstall(t, home, unfinishedJobs)
	f2 := &fakeLaunchctl{}
	res, err := run(options(f2, &logs))
	if err != nil || res.Migrated {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	if len(f2.calls) != 0 {
		t.Fatalf("launchctl appelé: %v", f2.calls)
	}
	if _, err := os.Stat(plistAt(home, "com.todown.watcher")); err != nil {
		t.Fatalf("agent retiré au second passage: %v", err)
	}
	if _, err := os.Stat(paths.LegacyStateDir()); err != nil {
		t.Fatalf("ancien dossier touché au second passage: %v", err)
	}
	if secrets.HasOpenSubtitles() {
		t.Fatal("compte repris au second passage")
	}
	if config.Load().EngineName() != config.EngineEmbedded {
		t.Fatalf("moteur changé au second passage: %+v", config.Load())
	}
}

func TestMigrateNothingToDo(t *testing.T) {
	home := fakeHome(t)
	// Credentials in the environment, but no legacy install: not taken.
	t.Setenv("OPENSUBTITLES_USERNAME", testUser)
	t.Setenv("OPENSUBTITLES_PASSWORD", testPass)
	f := &fakeLaunchctl{}
	var logs []string
	for _, goos := range []string{"darwin", "linux", "windows"} {
		o := options(f, &logs)
		o.GOOS = goos
		res, err := run(o)
		if err != nil || res.Migrated || len(res.Warnings) != 0 {
			t.Fatalf("%s: res = %+v err = %v", goos, res, err)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("launchctl appelé: %v", f.calls)
	}
	if secrets.HasOpenSubtitles() {
		t.Fatal("compte enregistré sans ancienne installation")
	}
	if _, err := os.Stat(filepath.Join(paths.ConfigDir(), "config.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("config écrite: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "Library", "LaunchAgents")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("LaunchAgents créé: %v", err)
	}
}

func TestMigrateFinishedJobsKeepEmbedded(t *testing.T) {
	home := fakeHome(t)
	legacyInstall(t, home, finishedJobs)
	var logs []string
	res, err := run(options(&fakeLaunchctl{}, &logs))
	if err != nil {
		t.Fatal(err)
	}
	c := config.Load()
	if c.EngineName() != config.EngineEmbedded || res.Engine != "" || c.FilmsDir != "/Volumes/Films" {
		t.Fatalf("config = %+v res = %+v", c, res)
	}
}

func TestMigrateJobsWithSourceKeepEmbedded(t *testing.T) {
	home := fakeHome(t)
	legacyInstall(t, home, `[{"hash":"aaa","title":"Matrix","state":"en attente","source":"magnet:?xt=urn:btih:aaa","added":"2026-11-01T10:00:00Z","updated":"2026-11-01T10:00:00Z"}]`)
	var logs []string
	if _, err := run(options(&fakeLaunchctl{}, &logs)); err != nil {
		t.Fatal(err)
	}
	if e := config.Load().EngineName(); e != config.EngineEmbedded {
		t.Fatalf("moteur = %q", e)
	}
}

func TestMigrateCredentialsFromEnvironmentFirst(t *testing.T) {
	home := fakeHome(t)
	legacyInstall(t, home, finishedJobs)
	t.Setenv("OPENSUBTITLES_USERNAME", "env-user")
	t.Setenv("OPENSUBTITLES_PASSWORD", "env-pass")
	var logs []string
	if _, err := run(options(&fakeLaunchctl{}, &logs)); err != nil {
		t.Fatal(err)
	}
	if u, p, _ := secrets.OpenSubtitles(); u != "env-user" || p != "env-pass" {
		t.Fatalf("compte = %q %q", u, p)
	}
	for _, l := range logs {
		if strings.Contains(l, "env-pass") {
			t.Fatalf("mot de passe journalisé: %q", l)
		}
	}
}

func TestMigrateKeepsStoredAccount(t *testing.T) {
	home := fakeHome(t)
	legacyInstall(t, home, finishedJobs)
	if err := secrets.SetOpenSubtitles("deja", "la"); err != nil {
		t.Fatal(err)
	}
	var logs []string
	if _, err := run(options(&fakeLaunchctl{}, &logs)); err != nil {
		t.Fatal(err)
	}
	if u, _, _ := secrets.OpenSubtitles(); u != "deja" {
		t.Fatalf("compte écrasé: %q", u)
	}
}

func TestAgentsRemovedOnlyAfterMove(t *testing.T) {
	home := fakeHome(t)
	legacyInstall(t, home, finishedJobs)
	f := &fakeLaunchctl{}
	var logs []string
	if _, err := run(options(f, &logs)); err != nil {
		t.Fatal(err)
	}
	// The plists are deleted only once the state has moved.
	if len(f.removed) != 2 {
		t.Fatalf("plists retirés: %v", f.removed)
	}
	for i, gone := range f.legacyGone {
		if !gone {
			t.Fatalf("%s retiré avant le déplacement de l'état", f.removed[i])
		}
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "bootstrap") {
			t.Fatalf("agent rechargé alors que tout a réussi: %v", f.calls)
		}
	}
}

func TestMoveFailureKeepsAgents(t *testing.T) {
	home := fakeHome(t)
	legacyInstall(t, home, unfinishedJobs)
	// The new state folder cannot be created: its parent is a file.
	write(t, filepath.Join(home, "newconfig", "todown"), "pas un dossier")
	f := &fakeLaunchctl{}
	var logs []string
	if _, err := run(options(f, &logs)); err == nil {
		t.Fatal("erreur attendue")
	}
	for _, label := range []string{"com.todown.watcher", "com.todown.lists"} {
		if _, err := os.Stat(plistAt(home, label)); err != nil {
			t.Fatalf("%s retiré malgré l'échec: %v", label, err)
		}
	}
	if len(f.removed) != 0 {
		t.Fatalf("plists retirés malgré l'échec: %v", f.removed)
	}
	// Stopped agents are loaded again.
	restored := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, "bootstrap gui/") {
			restored++
		}
	}
	if restored != 2 {
		t.Fatalf("agents non rechargés: %v", f.calls)
	}
	if _, err := os.Stat(filepath.Join(paths.LegacyStateDir(), "jobs.json")); err != nil {
		t.Fatalf("ancien état perdu: %v", err)
	}
	if secrets.HasOpenSubtitles() {
		t.Fatal("compte repris malgré l'échec")
	}
}

func TestLegacyWatcherStillRunning(t *testing.T) {
	home := fakeHome(t)
	legacyInstall(t, home, unfinishedJobs)
	// An old watcher (started by hand) holds its lock.
	l := flock.New(filepath.Join(paths.LegacyStateDir(), "watcher.lock"))
	if ok, err := l.TryLock(); !ok || err != nil {
		t.Fatalf("lock: %v %v", ok, err)
	}
	f := &fakeLaunchctl{}
	var logs []string
	var told []string
	o := options(f, &logs)
	o.Progress = func(m string) { told = append(told, m) }
	_, err := run(o)
	if !errors.Is(err, ErrLegacyRunning) || !strings.Contains(err.Error(), `pkill -f "todown __watch"`) {
		t.Fatalf("err = %v", err)
	}
	if len(told) != 1 || told[0] != StoppingMessage {
		t.Fatalf("progression = %v", told)
	}
	if _, err := os.Stat(paths.StateDir()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("nouveau dossier d'état créé: %v", err)
	}
	if _, err := os.Stat(plistAt(home, "com.todown.watcher")); err != nil {
		t.Fatalf("agent retiré: %v", err)
	}

	// Once it has stopped, the migration goes through.
	l.Unlock()
	if res, err := run(options(f, &logs)); err != nil || !res.Migrated {
		t.Fatalf("res = %+v err = %v", res, err)
	}
}

func TestNewStyleAgentIsKept(t *testing.T) {
	home := fakeHome(t)
	legacy := filepath.Join(home, ".local", "state", "todown")
	write(t, filepath.Join(legacy, "jobs.json"), finishedJobs)
	// Agent installed by the new todown (todown install): runs __serve.
	write(t, plistAt(home, "com.todown.watcher"), legacyPlist(home, "__serve", nil))
	f := &fakeLaunchctl{}
	var logs []string
	if _, err := run(options(f, &logs)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(plistAt(home, "com.todown.watcher")); err != nil {
		t.Fatalf("agent du nouveau todown retiré: %v", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("launchctl appelé: %v", f.calls)
	}
}

func TestAgentsNotTouchedOffMacOS(t *testing.T) {
	home := fakeHome(t)
	legacyInstall(t, home, finishedJobs)
	f := &fakeLaunchctl{}
	var logs []string
	o := options(f, &logs)
	o.GOOS = "linux"
	if _, err := run(o); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("launchctl appelé: %v", f.calls)
	}
	if _, err := os.Stat(plistAt(home, "com.todown.watcher")); err != nil {
		t.Fatalf("plist retiré hors macOS: %v", err)
	}
}

func TestBothStateFoldersExist(t *testing.T) {
	home := fakeHome(t)
	legacyInstall(t, home, unfinishedJobs)
	write(t, filepath.Join(paths.StateDir(), "jobs.json"), "[]")
	f := &fakeLaunchctl{}
	var logs []string
	res, err := run(options(f, &logs))
	if err != nil || res.Migrated || len(res.Warnings) == 0 {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("launchctl appelé: %v", f.calls)
	}
	if _, err := os.Stat(plistAt(home, "com.todown.watcher")); err != nil {
		t.Fatalf("agent retiré: %v", err)
	}
	if _, err := os.Stat(filepath.Join(paths.StateDir(), markerName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("marqueur écrit alors que rien n'a été repris")
	}
}

func TestTransmissionSettingsTaken(t *testing.T) {
	home := fakeHome(t)
	legacyInstall(t, home, unfinishedJobs)
	write(t, plistAt(home, "com.todown.watcher"), legacyPlist(home, "__watch", map[string]string{
		"TRANSMISSION_URL":  "http://nas:9091/transmission/rpc",
		"TRANSMISSION_USER": "tr-user",
		"TRANSMISSION_PASS": testPass,
	}))
	var logs []string
	res, err := run(options(&fakeLaunchctl{}, &logs))
	if err != nil {
		t.Fatal(err)
	}
	c := config.Load()
	if c.TransmissionURL != "http://nas:9091/transmission/rpc" || c.EngineName() != config.EngineTransmission {
		t.Fatalf("config = %+v", c)
	}
	if u, p := secrets.Transmission(); u != "tr-user" || p != testPass {
		t.Fatalf("identifiants Transmission = %q %q", u, p)
	}
	assertNoSecret(t, home, logs, res)
}

func TestCustomLegacyStateDirIsLeftAlone(t *testing.T) {
	home := fakeHome(t)
	custom := filepath.Join(home, "ailleurs")
	write(t, filepath.Join(custom, "jobs.json"), unfinishedJobs)
	write(t, plistAt(home, "com.todown.watcher"), legacyPlist(home, "__watch", map[string]string{
		"TODOWN_STATE_DIR":       custom,
		"OPENSUBTITLES_USERNAME": testUser,
		"OPENSUBTITLES_PASSWORD": testPass,
	}))
	f := &fakeLaunchctl{}
	var logs []string
	for i := 0; i < 2; i++ { // repeated at each launch
		res, err := run(options(f, &logs))
		if err != nil || res.Migrated || len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "TODOWN_STATE_DIR="+custom) {
			t.Fatalf("res = %+v err = %v", res, err)
		}
	}
	if len(f.calls) != 0 || len(f.removed) != 0 {
		t.Fatalf("agents touchés: %v %v", f.calls, f.removed)
	}
	if _, err := os.Stat(plistAt(home, "com.todown.watcher")); err != nil {
		t.Fatalf("agent retiré: %v", err)
	}
	if secrets.HasOpenSubtitles() {
		t.Fatal("compte repris")
	}
}

func TestDevBuildsDoNotMigrate(t *testing.T) {
	cases := []struct {
		name, version, migrate, noMigrate string
		want                              bool
	}{
		{"dev", "dev", "", "", false},
		{"vide", "", "", "", false},
		{"dev forcé", "dev", "1", "", true},
		{"release", "1.2.0", "", "", true},
		{"release refusée", "1.2.0", "", "1", false},
		{"dev forcé mais refusé", "dev", "1", "1", false},
		{"snapshot goreleaser", "0.0.1-dev+abc1234", "", "", false},
		{"pré-version", "1.2.0-rc.1", "", "", false},
		{"build local", "0.1.0-dev.1764250000", "", "", false},
		{"git describe", "1.2.0-4-gabc1234", "", "", false},
		{"release avec v", "v1.2.0", "", "", true},
		{"build local forcé", "0.1.0-dev.1764250000", "1", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := fakeHome(t)
			t.Setenv("TODOWN_MIGRATE", c.migrate)
			t.Setenv("TODOWN_NO_MIGRATE", c.noMigrate)
			legacyInstall(t, home, unfinishedJobs)
			f := &fakeLaunchctl{}
			var logs []string
			o := options(f, &logs)
			o.Version = c.version
			res, err := gated(o)
			if err != nil {
				t.Fatal(err)
			}
			if res.Migrated != c.want || (res.Skipped == "") != c.want {
				t.Fatalf("res = %+v", res)
			}
			_, legacyErr := os.Stat(paths.LegacyStateDir())
			if !c.want {
				if legacyErr != nil || len(f.calls) != 0 || len(f.removed) != 0 {
					t.Fatalf("ancienne installation touchée: %v %v %v", legacyErr, f.calls, f.removed)
				}
				if _, err := os.Stat(paths.StateDir()); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("nouveau dossier créé: %v", err)
				}
			}
		})
	}
}

func TestConflictWarningSaysWhatToDo(t *testing.T) {
	home := fakeHome(t)
	legacyInstall(t, home, unfinishedJobs)
	write(t, filepath.Join(paths.StateDir(), "jobs.json"), "[]")
	var logs []string
	for i := 0; i < 2; i++ { // repeated at each launch: no marker
		res, err := run(options(&fakeLaunchctl{}, &logs))
		if err != nil || len(res.Warnings) != 1 {
			t.Fatalf("res = %+v err = %v", res, err)
		}
		w := res.Warnings[0]
		for _, want := range []string{"Une ancienne installation de todown existe encore dans " + paths.LegacyStateDir(),
			"rien n'a été repris", "déplace ou supprime " + paths.StateDir()} {
			if !strings.Contains(w, want) {
				t.Fatalf("avertissement %q sans %q", w, want)
			}
		}
	}
}

func TestEmptyNewStateFolderIsReplaced(t *testing.T) {
	home := fakeHome(t)
	legacyInstall(t, home, unfinishedJobs)
	// Left by an app launch while the old watcher was running: no data.
	write(t, filepath.Join(paths.StateDir(), "todown.log"), "")
	write(t, filepath.Join(paths.StateDir(), "watcher.lock"), "")
	var logs []string
	res, err := run(options(&fakeLaunchctl{}, &logs))
	if err != nil || !res.Migrated {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	if list, err := jobs.List(); err != nil || len(list) != 2 {
		t.Fatalf("jobs = %+v err = %v", list, err)
	}
	if _, err := os.Stat(paths.StateDir() + ".avant-migration"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("dossier mis de côté encore là: %v", err)
	}
}

func TestBusyNewStateFolderIsKept(t *testing.T) {
	home := fakeHome(t)
	legacyInstall(t, home, unfinishedJobs)
	write(t, filepath.Join(paths.StateDir(), "serve.lock"), "")
	l := flock.New(filepath.Join(paths.StateDir(), "serve.lock"))
	if ok, err := l.TryLock(); !ok || err != nil {
		t.Fatal(ok, err)
	}
	defer l.Unlock()
	var logs []string
	res, err := run(options(&fakeLaunchctl{}, &logs))
	if err != nil || res.Migrated || len(res.Warnings) == 0 {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(paths.LegacyStateDir(), "jobs.json")); err != nil {
		t.Fatalf("ancien état touché: %v", err)
	}
}
