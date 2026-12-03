// Package secrets stores the OpenSubtitles account (and an optional personal
// API key) and the Transmission login in the OS keyring (Keychain, Credential Manager, Secret Service),
// falling back to a 0600 JSON file in the config directory when no keyring is
// usable.
package secrets

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/abroudoux/todown/internal/paths"
	"github.com/zalando/go-keyring"
)

const (
	service  = "todown"
	userKey  = "opensubtitles-user"
	passKey  = "opensubtitles-pass"
	apiKey   = "opensubtitles-apikey"
	trUser   = "transmission-user"
	trPass   = "transmission-pass"
	fileName = "secrets.json"
)

// Seams so tests can simulate partial keyring failures.
var (
	kGet    = keyring.Get
	kSet    = keyring.Set
	kDelete = keyring.Delete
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

// HasOpenSubtitles reports whether an account is stored, reading only the
// username (never the password).
func HasOpenSubtitles() bool {
	u, err := keyring.Get(service, userKey)
	if err == nil {
		return u != ""
	}
	fu, _, ferr := readFile()
	return ferr == nil && fu != ""
}

// Account returns the stored username (never the password) and where the
// account is kept: "keyring" or "file". With no account, where tells where
// one would go.
func Account() (user, where string) {
	u, err := keyring.Get(service, userKey)
	if err == nil && u != "" {
		return u, "keyring"
	}
	fu, _, ferr := readFile()
	if ferr == nil && fu != "" {
		return fu, "file"
	}
	if usable(err) {
		return "", "keyring"
	}
	return "", "file"
}

// SetOpenSubtitles stores the account.
func SetOpenSubtitles(user, pass string) error {
	if err := kSet(service, userKey, user); err == nil {
		if err := kSet(service, passKey, pass); err == nil {
			_ = updateFile(func(d *fileData) { d.User, d.Pass = "", "" })
			return nil
		}
		// Roll back so the keyring never holds a user without its password.
		_ = kDelete(service, userKey)
		_ = kDelete(service, passKey)
	}
	return updateFile(func(d *fileData) { d.User, d.Pass = user, pass })
}

// ClearOpenSubtitles removes the account from the keyring and the file.
// A missing entry is fine; any other keyring failure is returned (after the
// file has been removed) because a secret may still be stored.
func ClearOpenSubtitles() error {
	var kerr error
	for _, k := range []string{userKey, passKey} {
		if err := kDelete(service, k); err != nil && !errors.Is(err, keyring.ErrNotFound) && kerr == nil {
			kerr = err
		}
	}
	if err := updateFile(func(d *fileData) { d.User, d.Pass = "", "" }); err != nil {
		return err
	}
	return kerr
}

// APIKey returns the personal OpenSubtitles API key stored by the user (or
// migrated from an older todown), or "" if none. It overrides the app's own
// key, not the OPENSUBTITLES_API_KEY environment variable.
func APIKey() string {
	k, err := kGet(service, apiKey)
	if err == nil && k != "" {
		return k
	}
	d, ferr := readData()
	if ferr != nil {
		return ""
	}
	return d.APIKey
}

// hasKey caches HasAPIKey (asked at every status) per secrets file, so the
// keyring is not read each time; Set/ClearAPIKey invalidate it.
var hasKey struct {
	sync.Mutex
	path  string
	known bool
	value bool
}

// HasAPIKey reports whether a personal API key is stored (cached).
func HasAPIKey() bool {
	hasKey.Lock()
	defer hasKey.Unlock()
	if !hasKey.known || hasKey.path != filePath() {
		hasKey.path, hasKey.known, hasKey.value = filePath(), true, APIKey() != ""
	}
	return hasKey.value
}

func forgetHasKey() {
	hasKey.Lock()
	hasKey.known = false
	hasKey.Unlock()
}

// SetAPIKey stores the personal API key.
func SetAPIKey(key string) error {
	defer forgetHasKey()
	if err := kSet(service, apiKey, key); err == nil {
		_ = updateFile(func(d *fileData) { d.APIKey = "" })
		return nil
	}
	return updateFile(func(d *fileData) { d.APIKey = key })
}

// ClearAPIKey removes the personal API key from the keyring and the file.
func ClearAPIKey() error {
	defer forgetHasKey()
	var kerr error
	if err := kDelete(service, apiKey); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		kerr = err
	}
	if err := updateFile(func(d *fileData) { d.APIKey = "" }); err != nil {
		return err
	}
	return kerr
}

// Transmission returns the stored login of transmission-daemon (taken over
// from an older todown), or empty strings.
func Transmission() (user, pass string) {
	u, err := kGet(service, trUser)
	if err == nil && u != "" {
		p, _ := kGet(service, trPass)
		return u, p
	}
	d, ferr := readData()
	if ferr != nil {
		return "", ""
	}
	return d.TrUser, d.TrPass
}

// SetTransmission stores the login of transmission-daemon.
func SetTransmission(user, pass string) error {
	if err := kSet(service, trUser, user); err == nil {
		if err := kSet(service, trPass, pass); err == nil {
			_ = updateFile(func(d *fileData) { d.TrUser, d.TrPass = "", "" })
			return nil
		}
		_ = kDelete(service, trUser)
		_ = kDelete(service, trPass)
	}
	return updateFile(func(d *fileData) { d.TrUser, d.TrPass = user, pass })
}

// Stored reports whether todown keeps any secret: an OpenSubtitles
// account, a personal API key, a Transmission login or the secrets file.
func Stored() bool {
	if _, err := os.Stat(filePath()); err == nil {
		return true
	}
	for _, k := range []string{userKey, apiKey, trUser} {
		if v, err := kGet(service, k); err == nil && v != "" {
			return true
		}
	}
	return false
}

// ClearAll removes every secret of todown from the keyring, when one is
// usable (otherwise nothing can be stored there), then the secrets file. A
// missing entry is fine; it keeps going after a failure and returns the
// first one.
func ClearAll() error {
	defer forgetHasKey()
	var first error
	if _, err := kGet(service, userKey); usable(err) {
		for _, k := range []string{userKey, passKey, apiKey, trUser, trPass} {
			if err := kDelete(service, k); err != nil && !errors.Is(err, keyring.ErrNotFound) && first == nil {
				first = err
			}
		}
	}
	if err := removeFile(); err != nil && first == nil {
		first = err
	}
	return first
}

type fileData struct {
	User   string `json:"opensubtitles_user"`
	Pass   string `json:"opensubtitles_pass"`
	APIKey string `json:"opensubtitles_api_key,omitempty"`
	TrUser string `json:"transmission_user,omitempty"`
	TrPass string `json:"transmission_pass,omitempty"`
}

func readFile() (string, string, error) {
	d, err := readData()
	return d.User, d.Pass, err
}

func readData() (fileData, error) {
	var d fileData
	b, err := os.ReadFile(filePath())
	if errors.Is(err, os.ErrNotExist) {
		return d, nil
	}
	if err != nil {
		return d, err
	}
	err = json.Unmarshal(b, &d)
	return d, err
}

// updateFile changes the file with fn; an empty result removes the file.
func updateFile(fn func(*fileData)) error {
	d, err := readData()
	if err != nil {
		d = fileData{} // unreadable: start over
	}
	fn(&d)
	if d == (fileData{}) {
		return removeFile()
	}
	return writeFile(d)
}

func writeFile(d fileData) error {
	dir := paths.ConfigDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(d)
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
