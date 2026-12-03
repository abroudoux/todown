// Package uninstall removes what todown installed on this computer: the
// relaunch agents, the todown:// links, the secrets, the settings and state
// folders, the command link and, last, the app itself. Films are never
// deleted: a .mkv found in a removed folder is first moved to the films
// folder, and the films folder itself is never removed.
package uninstall

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/deeplink"
	"github.com/abroudoux/todown/internal/paths"
	"github.com/abroudoux/todown/internal/secrets"
	"github.com/abroudoux/todown/internal/update"
)

// Item is one thing the uninstall removes, shown before confirming.
type Item struct {
	Label string
	Path  string
}

// Seams replaced by the tests, which must never touch launchd or the
// registry of the real system.
var (
	launchctl = func(args ...string) error {
		return exec.Command("launchctl", args...).Run()
	}
	linksRegistered = deeplink.Registered
	unregisterLinks = deeplink.Unregister
)

// Plan lists what Run would remove, for the confirmation. Only what exists
// is listed, except the app, which always is.
func Plan(exe string) []Item {
	exe = resolve(exe)
	items := []Item{{"L'app todown", update.Target(exe)}}
	if link := commandLink(exe); link != "" {
		items = append(items, Item{"La commande todown (~/.local/bin/todown)", link})
	}
	if dirs := existingDirs(); len(dirs) > 0 {
		items = append(items, Item{"Réglages, état et journal", dirs[0]})
	}
	if exists(paths.ToolsDir()) {
		items = append(items, Item{"ffmpeg et ffprobe téléchargés", paths.ToolsDir()})
	}
	if secrets.Stored() {
		items = append(items, Item{"Identifiants OpenSubtitles et Transmission", ""})
	}
	if where := linksRegistered(); where != "" {
		items = append(items, Item{"Liens todown:// et « Ouvrir avec todown » des .torrent", where})
	}
	if plists := agentPlists(); len(plists) > 0 {
		items = append(items, Item{"Agent de relance", plists[0]})
	}
	return items
}

// Run removes everything Plan lists: agents, links, secrets, folders, the
// command link and the app last. It keeps going after an error and returns
// them all.
func Run(exe string) []error {
	exe = resolve(exe)
	films := filepath.Clean(config.FilmsDir()) // read before the settings go
	var errs []error
	add := func(what string, err error) {
		if err != nil {
			errs = append(errs, fmt.Errorf("%s : %w", what, err))
		}
	}
	add("agent de relance", RemoveAgents())
	add("liens todown:// et .torrent", unregisterLinks())
	add("identifiants", secrets.ClearAll())
	for _, dir := range dirs() {
		add(dir, removeDir(dir, films))
	}
	if link := commandLink(exe); link != "" {
		add(link, os.Remove(link))
	}
	add("app todown", removeApp(update.Target(exe)))
	return errs
}

// dirs are the folders of todown, without duplicates.
func dirs() []string {
	var out []string
	seen := map[string]bool{}
	for _, d := range []string{paths.ConfigDir(), paths.DataDir(), paths.StateDir(), paths.LegacyStateDir()} {
		d = filepath.Clean(d)
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

func existingDirs() []string {
	var out []string
	for _, d := range dirs() {
		if exists(d) {
			out = append(out, d)
		}
	}
	return out
}

// commandLink returns ~/.local/bin/todown when it is a link to this app
// (exe, or a file inside the app's bundle), "" otherwise.
func commandLink(exe string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	link := filepath.Join(home, ".local", "bin", "todown")
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		return ""
	}
	dest, err := filepath.EvalSymlinks(link)
	if err != nil {
		return ""
	}
	if dest == exe || within(dest, resolve(update.Target(exe))) {
		return link
	}
	return ""
}

// removeDir moves the films found in dir to the films folder, then removes
// dir, except the films folder when it lies inside. A film that cannot be
// moved keeps dir in place.
func removeDir(dir, films string) error {
	if !exists(dir) {
		return nil
	}
	if err := rescueFilms(dir, films); err != nil {
		return err
	}
	return removeExcept(dir, films)
}

func rescueFilms(dir, films string) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if filepath.Clean(p) == films {
			return filepath.SkipDir
		}
		if !d.Type().IsRegular() || !strings.EqualFold(filepath.Ext(p), ".mkv") {
			return nil
		}
		if err := os.MkdirAll(films, 0o755); err != nil {
			return err
		}
		return moveFile(p, freeName(films, filepath.Base(p)))
	})
}

// removeExcept removes dir, keeping keep (and the folders leading to it)
// when it lies inside dir.
func removeExcept(dir, keep string) error {
	if !within(keep, dir) {
		return os.RemoveAll(dir)
	}
	if filepath.Clean(dir) == keep {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		errs = append(errs, removeExcept(filepath.Join(dir, e.Name()), keep))
	}
	return errors.Join(errs...)
}

// freeName returns dir/name, or dir/"name (2).ext", (3)… when taken.
func freeName(dir, name string) string {
	p := filepath.Join(dir, name)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for n := 2; exists(p); n++ {
		p = filepath.Join(dir, stem+" ("+strconv.Itoa(n)+")"+ext)
	}
	return p
}

// moveFile renames src to dst, copying across disks.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(dst)
		return err
	}
	return os.Remove(src)
}

// within reports whether p is base or lies inside it.
func within(p, base string) bool {
	rel, err := filepath.Rel(base, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func resolve(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
