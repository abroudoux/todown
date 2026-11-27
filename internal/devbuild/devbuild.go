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

// Fingerprint identifies the state of the sources in dir (a git checkout):
// the commit, the uncommitted changes and the new files not ignored.
func Fingerprint(dir string) (string, error) {
	h := sha256.New()
	head, err := git(dir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	h.Write(head)
	diff, err := git(dir, "diff", "HEAD", "--binary")
	if err != nil {
		return "", err
	}
	h.Write(diff)
	others, err := git(dir, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", err
	}
	for _, name := range bytes.Split(others, []byte{0}) {
		if len(name) == 0 {
			continue
		}
		h.Write(name)
		h.Write([]byte{0})
		f, err := os.Open(filepath.Join(dir, string(name)))
		if err != nil {
			continue // removed meanwhile
		}
		io.Copy(h, f)
		f.Close()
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
