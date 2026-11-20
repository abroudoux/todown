// Package secrets stores the OpenSubtitles account in the OS keyring
// (Keychain, Credential Manager, Secret Service), falling back to a 0600 JSON
// file in the config directory when no keyring is usable.
package secrets

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/abroudoux/todown/internal/paths"
	"github.com/zalando/go-keyring"
)

const (
	service  = "todown"
	userKey  = "opensubtitles-user"
	passKey  = "opensubtitles-pass"
	fileName = "secrets.json"
)

func filePath() string { return filepath.Join(paths.ConfigDir(), fileName) }

// usable reports whether err means the keyring itself works.
func usable(err error) bool { return err == nil || errors.Is(err, keyring.ErrNotFound) }

// Backend returns "keyring" when the OS keyring works, "file" otherwise.
func Backend() string {
	_, err := keyring.Get(service, userKey)
	if usable(err) {
		return "keyring"
	}
	return "file"
}

// OpenSubtitles returns the stored account, or empty strings if none.
func OpenSubtitles() (user, pass string, err error) {
	u, err := keyring.Get(service, userKey)
	if usable(err) {
		if err != nil { // not found in keyring
			return readFile()
		}
		p, perr := keyring.Get(service, passKey)
		if perr != nil && !errors.Is(perr, keyring.ErrNotFound) {
			return readFile()
		}
		return u, p, nil
	}
	return readFile()
}

// SetOpenSubtitles stores the account.
func SetOpenSubtitles(user, pass string) error {
	if err := keyring.Set(service, userKey, user); err == nil {
		if err := keyring.Set(service, passKey, pass); err == nil {
			_ = removeFile()
			return nil
		}
	}
	return writeFile(user, pass)
}

// ClearOpenSubtitles removes the account from the keyring and the file.
// An unavailable keyring holds nothing to clear, so only the file matters then.
func ClearOpenSubtitles() error {
	for _, k := range []string{userKey, passKey} {
		_ = keyring.Delete(service, k)
	}
	return removeFile()
}

type fileData struct {
	User string `json:"opensubtitles_user"`
	Pass string `json:"opensubtitles_pass"`
}

func readFile() (string, string, error) {
	b, err := os.ReadFile(filePath())
	if errors.Is(err, os.ErrNotExist) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	var d fileData
	if err := json.Unmarshal(b, &d); err != nil {
		return "", "", err
	}
	return d.User, d.Pass, nil
}

func writeFile(user, pass string) error {
	dir := paths.ConfigDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(fileData{User: user, Pass: pass})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, fileName+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filePath())
}

func removeFile() error {
	if err := os.Remove(filePath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
