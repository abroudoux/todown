package deeplink

import "golang.org/x/sys/windows/registry"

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
