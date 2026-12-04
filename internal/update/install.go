package update

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/abroudoux/todown/internal/proc"
	"github.com/abroudoux/todown/internal/version"
)

// ErrBadSum: the download does not match its SHA256SUMS entry, or has none.
var ErrBadSum = errors.New("le fichier téléchargé ne correspond pas à son empreinte")

// ErrNotWritable: the app's folder cannot be modified.
var ErrNotWritable = errors.New("le dossier de l'app n'est pas modifiable")

// rename is os.Rename (replaced by the tests to interrupt a swap).
var rename = os.Rename

// run executes a system command without a console window (replaced by the tests).
var run = func(name string, args ...string) error {
	out, err := proc.Hide(exec.Command(name, args...)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s : %w (%s)", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Download fetches r.Asset into dir and checks it against SHA256SUMS. The
// file is written as <name>.part and renamed once verified; on any error
// nothing is left in dir.
func Download(ctx context.Context, hc *http.Client, r Release, dir string, progress func(done, total int64)) (string, error) {
	want, err := expectedSum(ctx, hc, r)
	if err != nil {
		return "", err
	}
	resp, err := get(ctx, hc, r.Asset.URL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	total := resp.ContentLength
	if total <= 0 {
		total = r.Asset.Size
	}
	final := filepath.Join(dir, r.Asset.Name)
	part := final + ".part"
	f, err := os.Create(part)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	var done int64
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err = f.Write(buf[:n]); err != nil {
				break
			}
			h.Write(buf[:n])
			done += int64(n)
			if progress != nil {
				progress(done, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			err = fmt.Errorf("téléchargement interrompu : %w", rerr)
			break
		}
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != want {
		err = ErrBadSum
	}
	if err == nil {
		err = os.Rename(part, final)
	}
	if err != nil {
		_ = os.Remove(part)
		return "", err
	}
	return final, nil
}

// expectedSum reads the asset's hex SHA-256 from the release's SHA256SUMS.
func expectedSum(ctx context.Context, hc *http.Client, r Release) (string, error) {
	if r.SumsURL == "" {
		return "", fmt.Errorf("%w : la version n'a pas de SHA256SUMS", ErrBadSum)
	}
	resp, err := get(ctx, hc, r.SumsURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == r.Asset.Name {
			return strings.ToLower(f[0]), nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("SHA256SUMS illisible : %w", err)
	}
	return "", fmt.Errorf("%w : %s absent de SHA256SUMS", ErrBadSum, r.Asset.Name)
}

func get(ctx context.Context, hc *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "todown/"+version.Version)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("téléchargement impossible : %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("téléchargement refusé (%d)", resp.StatusCode)
	}
	return resp, nil
}

// CleanOld removes what a previous update left behind: todown.exe.old on
// Windows, .todown-old.app next to the bundle on macOS. It reports whether
// nothing is left: on Windows the old exe cannot go while the old host
// still runs it, so the caller tries again.
func CleanOld(exe string) bool {
	var old string
	switch goos {
	case "windows":
		old = exe + ".old"
		_ = os.Remove(old)
	case "darwin":
		old = filepath.Join(filepath.Dir(Target(exe)), ".todown-old.app")
		_ = os.RemoveAll(old)
	default:
		return true
	}
	_, err := os.Lstat(old)
	return os.IsNotExist(err)
}

// writable checks that dir accepts new files, wrapping ErrNotWritable.
func writable(dir string) error {
	f, err := os.CreateTemp(dir, ".todown-write-test-")
	if err != nil {
		return fmt.Errorf("%w : %s", ErrNotWritable, dir)
	}
	f.Close()
	return os.Remove(f.Name())
}

// swapFile replaces exe with newPath's content. The copy is written next to
// exe first (exe+".new") so the swap is a rename on the same volume. Windows
// cannot overwrite a running exe but can rename it: exe moves to exe+".old"
// (removed by CleanOld) and is put back if the second rename fails.
// Elsewhere the rename over exe is atomic.
func swapFile(newPath, exe string) error {
	tmp := exe + ".new"
	if err := copyFile(newPath, tmp, 0o755); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if goos != "windows" {
		if err := os.Rename(tmp, exe); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		return nil
	}
	old := exe + ".old"
	_ = os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, exe); err != nil {
		_ = os.Rename(old, exe)
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(dst, mode) // OpenFile's mode is filtered by umask
}

// waitThen is the sh script that waits for process $1 to exit (20 s at
// most, then kills it) before running the command that follows it, so the
// new version does not meet the old one's single-instance lock.
const waitThen = `i=0; while kill -0 "$1" 2>/dev/null; do i=$((i+1)); [ "$i" -ge 100 ] && kill -9 "$1" 2>/dev/null; sleep 0.2; done; exec `

// startRelaunch starts the waiter that launches target once this process has
// exited, without waiting for it.
func startRelaunch(target string) error {
	cmd := relaunchCmd(os.Getpid(), target)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("relance de todown impossible : %w", err)
	}
	return cmd.Process.Release()
}

// installFile is Install for Windows and Linux: swap the binary in place,
// then relaunch it.
func installFile(downloaded, exe string) (func() error, error) {
	if err := writable(filepath.Dir(exe)); err != nil {
		return nil, err
	}
	if err := swapFile(downloaded, exe); err != nil {
		return nil, fmt.Errorf("remplacement de l'app impossible : %w", err)
	}
	_ = os.Remove(downloaded)
	return func() error { return startRelaunch(exe) }, nil
}
