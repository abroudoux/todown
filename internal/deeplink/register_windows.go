package deeplink

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

// classKey is the registry key declaring todown:// under HKEY_CURRENT_USER.
const classKey = `Software\Classes\` + Scheme

// Register declares todown:// so that a click on a todown link starts exe
// with the link as argument (written again only when it changed).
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

// Registered returns the registry key declaring todown://, or "" if none.
func Registered() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, classKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	k.Close()
	return `HKCU\` + classKey
}

// Unregister removes HKCU\Software\Classes\todown and its subkeys.
func Unregister() error {
	return deleteTree(registry.CURRENT_USER, classKey)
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
