package deeplink

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

// classKey is the registry key declaring todown:// under HKEY_CURRENT_USER.
const classKey = `Software\Classes\` + Scheme

// Register declares todown:// so that a click on a todown link starts exe
// with the link as argument, and todown among the apps that open .torrent
// files (written again only when it changed).
func Register(exe string) error {
	for _, v := range windowsEntries(exe) {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, v.Key, registry.QUERY_VALUE|registry.SET_VALUE)
		if err != nil {
			return err
		}
		if cur, _, err := k.GetStringValue(v.Name); err != nil || cur != v.Value {
			err = k.SetStringValue(v.Name, v.Value)
		}
		k.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// Registered returns a registry key declaring todown:// or « Ouvrir avec
// todown » for .torrent files, or "" if none is left.
func Registered() string {
	for _, key := range []string{classKey, torrentClassKey} {
		if k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE); err == nil {
			k.Close()
			return `HKCU\` + key
		}
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, torrentOpenWithKey, registry.QUERY_VALUE); err == nil {
		_, _, err := k.GetValue(TorrentProgID, nil)
		k.Close()
		if err == nil {
			return `HKCU\` + torrentOpenWithKey
		}
	}
	return ""
}

// Unregister removes HKCU\Software\Classes\todown and todown.torrent with
// their subkeys, and todown from the apps that open .torrent files (the
// .torrent key itself, shared with other apps, stays).
func Unregister() error {
	if err := deleteTree(registry.CURRENT_USER, classKey); err != nil {
		return err
	}
	if err := deleteTree(registry.CURRENT_USER, torrentClassKey); err != nil {
		return err
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, torrentOpenWithKey, registry.SET_VALUE)
	if errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		return nil
	}
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.DeleteValue(TorrentProgID); err != nil && !errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		return err
	}
	return nil
}

// deleteTree deletes key and its subkeys (registry.DeleteKey needs an empty
// key). A missing key is fine.
func deleteTree(root registry.Key, path string) error {
	k, err := registry.OpenKey(root, path, registry.ENUMERATE_SUB_KEYS)
	if errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		return nil
	}
	if err != nil {
		return err
	}
	subs, err := k.ReadSubKeyNames(-1)
	k.Close()
	if err != nil {
		return err
	}
	for _, s := range subs {
		if err := deleteTree(root, path+`\`+s); err != nil {
			return err
		}
	}
	err = registry.DeleteKey(root, path)
	if errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		return nil
	}
	return err
}
