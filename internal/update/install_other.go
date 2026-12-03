//go:build !darwin && !windows && !linux

package update

// Install: no release file exists for this system.
func Install(downloaded, exe string) (func() error, error) {
	return nil, ErrNoAsset
}
