package update

// Install replaces exe with the downloaded todown.exe; the running exe is
// kept as todown.exe.old until CleanOld. It returns the function that starts
// the new version.
func Install(downloaded, exe string) (func() error, error) {
	return installFile(downloaded, exe)
}
