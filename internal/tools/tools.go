// Package tools checks and installs the helper binaries (ffmpeg, ffprobe)
// into todown's own folder, without admin rights.
package tools

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/abroudoux/todown/internal/paths"
	"github.com/ulikunitz/xz"

	"github.com/abroudoux/todown/internal/proc"
)

// Check is the state of one tool on this machine.
type Check struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Path      string `json:"path,omitempty"`
	Version   string `json:"version,omitempty"`
	// Installable: todown can download it for this platform (set by
	// package setup from the Manifest).
	Installable bool `json:"installable"`
}

// OfflineMsg ends the error of a download that could not reach the server.
const OfflineMsg = "pas de connexion internet"

var names = []string{"ffmpeg", "ffprobe"}

// brewDirs are searched on macOS after PATH (a Finder-launched app has a short PATH).
var brewDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}

func exeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// find looks for name in ToolsDir, then PATH, then Homebrew on macOS.
func find(name string) (string, bool) {
	file := exeName(name)
	if p := filepath.Join(paths.ToolsDir(), file); isFile(p) {
		return p, true
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, true
	}
	if runtime.GOOS == "windows" {
		// winget adds its folder to PATH only for programs started after the
		// install: look there too, so « Réessayer » finds it right away.
		if p, ok := findWinget(file); ok {
			return p, true
		}
	}
	if runtime.GOOS == "darwin" {
		for _, d := range brewDirs {
			p := filepath.Join(d, file)
			if isFile(p) {
				return p, true
			}
		}
	}
	return "", false
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// CheckAll reports where each tool is found, if anywhere.
func CheckAll() []Check {
	var out []Check
	for _, n := range names {
		c := Check{Name: n}
		if p, ok := find(n); ok {
			c.Installed, c.Path, c.Version = true, p, version(p)
		}
		out = append(out, c)
	}
	return out
}

// Path returns the location of the tool name.
func Path(name string) (string, error) {
	if p, ok := find(name); ok {
		return p, nil
	}
	return "", fmt.Errorf("%s introuvable — installe-le depuis l'app ou avec ton gestionnaire de paquets", name)
}

// version runs "<bin> -version" and returns the version token of the first
// line ("ffmpeg version 7.1 ..." gives "7.1"), or "" on any failure.
func version(bin string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := proc.Hide(exec.CommandContext(ctx, bin, "-version")).Output()
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(out), "\n")
	f := strings.Fields(line)
	for i, w := range f {
		if w == "version" && i+1 < len(f) {
			return f[i+1]
		}
	}
	return ""
}

// Install downloads t, checks its SHA-256, extracts t.Bin from the archive
// and moves it atomically into ToolsDir. The checked archive is kept until
// CleanArchives, so tools sharing it (ffmpeg and ffprobe on Windows) download
// it once. On any failure nothing else is left behind.
func Install(ctx context.Context, t Tool, progress func(done, total int64)) (err error) {
	if t.SHA256 == "" {
		return fmt.Errorf("%s : outil non disponible pour cette plateforme", t.Name)
	}
	if !filepath.IsLocal(t.Bin) {
		return fmt.Errorf("%s : chemin d'archive invalide %q", t.Name, t.Bin)
	}
	dir := paths.ToolsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	archive := filepath.Join(dir, archivePrefix+t.SHA256)
	if !hasSHA256(archive, t.SHA256) {
		partial := filepath.Join(dir, ".partial-"+t.Name)
		defer os.Remove(partial)
		if err := download(ctx, t, partial, progress); err != nil {
			return err
		}
		if err := os.Rename(partial, archive); err != nil {
			return err
		}
	} else if progress != nil {
		progress(1, 1)
	}

	tmp, err := os.CreateTemp(dir, ".extract-"+t.Name+"-*")
	if err != nil {
		return err
	}
	defer func() {
		tmp.Close()
		if err != nil {
			os.Remove(tmp.Name())
		}
	}()
	if err := extract(archive, t.Bin, tmp); err != nil {
		return fmt.Errorf("%s : extraction impossible : %w", t.Name, err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(tmp.Name(), 0o755); err != nil {
			return err
		}
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, exeName(t.Name)))
}

type countingReader struct {
	r           io.Reader
	done, total int64
	progress    func(done, total int64)
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.done += int64(n)
	if n > 0 && c.progress != nil {
		c.progress(c.done, c.total)
	}
	return n, err
}

func download(ctx context.Context, t Tool, dst string, progress func(done, total int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.URL, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		var opErr *net.OpError
		// Only a failed dial (DNS lookup or connect) means no connection.
		if ctx.Err() == nil && errors.As(err, &opErr) && opErr.Op == "dial" {
			return fmt.Errorf("%s : %s (%w)", t.Name, OfflineMsg, err)
		}
		return fmt.Errorf("%s : téléchargement impossible : %w", t.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s : téléchargement impossible (HTTP %d)", t.Name, resp.StatusCode)
	}

	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	h := sha256.New()
	cr := &countingReader{r: resp.Body, total: resp.ContentLength, progress: progress}
	_, err = io.Copy(io.MultiWriter(f, h), cr)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%s : téléchargement interrompu : %w", t.Name, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, t.SHA256) {
		return fmt.Errorf("%s : empreinte SHA-256 incorrecte, fichier refusé", t.Name)
	}
	return nil
}

// extract copies the entry bin of the zip or tar.xz archive at src into w.
func extract(src, bin string, w io.Writer) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	magic := make([]byte, 6)
	if _, err := io.ReadFull(f, magic); err != nil {
		return errors.New("archive illisible")
	}
	switch {
	case bytes.HasPrefix(magic, []byte("PK")):
		return extractZip(src, bin, w)
	case bytes.HasPrefix(magic, []byte{0xfd, '7', 'z', 'X', 'Z', 0x00}):
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		return extractTarXz(f, bin, w)
	}
	return errors.New("format d'archive non reconnu")
}

func sameEntry(name, bin string) bool {
	return path.Clean(strings.ReplaceAll(name, "\\", "/")) == bin
}

func extractZip(src, bin string, w io.Writer) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, e := range zr.File {
		if e.FileInfo().IsDir() || !sameEntry(e.Name, bin) {
			continue
		}
		rc, err := e.Open()
		if err != nil {
			return err
		}
		defer rc.Close()
		_, err = io.Copy(w, rc)
		return err
	}
	return fmt.Errorf("%s absent de l'archive", bin)
}

func extractTarXz(r io.Reader, bin string, w io.Writer) error {
	xr, err := xz.NewReader(r)
	if err != nil {
		return err
	}
	tr := tar.NewReader(xr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%s absent de l'archive", bin)
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg || !sameEntry(h.Name, bin) {
			continue
		}
		_, err = io.Copy(w, tr)
		return err
	}
}

// findWinget looks for file where winget puts ffmpeg (Gyan.FFmpeg): its
// links folder, then the package folder.
func findWinget(file string) (string, bool) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return "", false
	}
	winget := filepath.Join(base, "Microsoft", "WinGet")
	if p := filepath.Join(winget, "Links", file); isFile(p) {
		return p, true
	}
	matches, _ := filepath.Glob(filepath.Join(winget, "Packages", "Gyan.FFmpeg*", "*", "bin", file))
	for _, p := range matches {
		if isFile(p) {
			return p, true
		}
	}
	return "", false
}

// Manual says how to install ffmpeg (and ffprobe, which comes with it) by
// hand, when todown cannot download it: Steps, then the Command to paste in
// a terminal, then After.
type Manual struct {
	Steps   string
	Command string
	After   string
}

// ManualInstall is the Manual for goos.
func ManualInstall(goos string) Manual {
	after := "Quand c'est fini, reviens ici et clique sur Réessayer."
	switch goos {
	case "windows":
		return Manual{"Ouvre le menu Démarrer, tape « Terminal » et ouvre-le, colle cette commande puis appuie sur Entrée :", "winget install Gyan.FFmpeg", after}
	case "darwin":
		return Manual{"Ouvre l'app Terminal, colle cette commande puis appuie sur Entrée (il faut Homebrew, voir brew.sh) :", "brew install ffmpeg", after}
	}
	return Manual{"Ouvre un terminal, colle cette commande puis appuie sur Entrée (Debian, Ubuntu ; sinon le gestionnaire de paquets de ton système) :", "sudo apt install ffmpeg", after}
}

// archivePrefix names the downloaded archives kept in ToolsDir.
const archivePrefix = ".archive-"

// CleanArchives removes the archives Install kept (call it once the tools
// are installed).
func CleanArchives() {
	matches, _ := filepath.Glob(filepath.Join(paths.ToolsDir(), archivePrefix+"*"))
	for _, m := range matches {
		os.Remove(m)
	}
}

// hasSHA256 reports whether the file at p exists with that SHA-256.
func hasSHA256(p, want string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	return strings.EqualFold(hex.EncodeToString(h.Sum(nil)), want)
}
