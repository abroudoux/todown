// Package devbuild lets a todown built from its sources rebuild itself when
// they change: the build records where the sources are (SourceDir) and their
// fingerprint (version.Fingerprint); at launch the app compares it with the
// sources' current fingerprint. Builds given to others have no SourceDir on
// their machine, so they never rebuild.
package devbuild

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/abroudoux/todown/internal/paths"
)

func sourceFile() string { return filepath.Join(paths.ConfigDir(), "source-dir") }

// SourceDir is the folder of the sources this todown is built from, or ""
// (not a build from sources, or the folder is gone).
func SourceDir() string {
	data, err := os.ReadFile(sourceFile())
	if err != nil {
		return ""
	}
	dir := strings.TrimSpace(string(data))
	if dir == "" || !isFile(filepath.Join(dir, "scripts", "build.sh")) {
		return ""
	}
	return dir
}

// SetSourceDir records dir as the sources of the installed todown.
func SetSourceDir(dir string) error {
	if err := os.MkdirAll(paths.ConfigDir(), 0o755); err != nil {
		return err
	}
	return os.WriteFile(sourceFile(), []byte(dir+"\n"), 0o644)
}

// Fingerprint identifies the content of the sources in dir (a git
// checkout): every file git tracks or would track (not ignored), as it is on
// disk, build/ (the binaries, kept in the repository) aside. Committing does
// not change it, editing a file does.
func Fingerprint(dir string) (string, error) {
	list, err := git(dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return "", err
	}
	var names []string
	for _, n := range strings.Split(string(list), "\x00") {
		if n != "" && !strings.HasPrefix(n, "build/") {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	names = slices.Compact(names) // tracked files appear once per stage
	h := sha256.New()
	for _, n := range names {
		f, err := os.Open(filepath.Join(dir, n))
		if err != nil {
			continue // deleted, not committed yet
		}
		fh := sha256.New()
		_, err = io.Copy(fh, f)
		f.Close()
		if err != nil {
			continue // a folder (submodule) or unreadable
		}
		fmt.Fprintf(h, "%s\x00%x\n", n, fh.Sum(nil))
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

func git(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0") // never write the index
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w (%s)", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}
