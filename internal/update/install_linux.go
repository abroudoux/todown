package update

import (
	"os/exec"
	"strconv"
	"syscall"
)

// Install replaces exe with the downloaded binary (atomic rename, mode 0755)
// and returns the function that starts the new version once this process has
// exited: the caller must quit right after calling it.
func Install(downloaded, exe string) (func() error, error) {
	return installFile(downloaded, exe)
}

// relaunchCmd waits in its own process group for pid to exit, then starts exe.
func relaunchCmd(pid int, exe string) *exec.Cmd {
	cmd := exec.Command("/bin/sh", "-c", waitThen+`"$2"`, "sh", strconv.Itoa(pid), exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}
