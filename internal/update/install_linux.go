package update

// Install replaces exe with the downloaded binary (atomic rename, mode 0755)
// and returns the function that starts the new version.
func Install(downloaded, exe string) (func() error, error) {
	return installFile(downloaded, exe)
}
